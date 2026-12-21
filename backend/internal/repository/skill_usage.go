// 封装技能的技能费账单与使用流水。
//
// 同一技能会话的多笔模型订单共享一笔技能费。预留、结算和退款都在付款账户已加锁的事务内完成。

package repository

import (
	"encoding/json"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"yingce/backend/internal/model"
)

// SealedSkillFeeIdempotencyKey 是模型账单对应的技能费账单幂等键。
func SealedSkillFeeIdempotencyKey(modelOrderID string) string {
	return "skill:" + modelOrderID
}

// BillingOrdersForTask includes skill fees, which link to model orders by
// idempotency key and deliberately have no task ID of their own.
func (r *Repository) BillingOrdersForTask(userID, taskID string) ([]model.BillingOrder, error) {
	var orders []model.BillingOrder
	if userID == "" || taskID == "" {
		return nil, nil
	}
	if err := r.db.Where("user_id = ? AND task_id = ?", userID, taskID).Find(&orders).Error; err != nil || len(orders) == 0 {
		return orders, err
	}
	keys := make([]string, 0, len(orders))
	for _, order := range orders {
		keys = append(keys, SealedSkillFeeIdempotencyKey(order.ID))
	}
	var fees []model.BillingOrder
	if err := r.db.Where("user_id = ? AND idempotency_key IN ?", userID, keys).Find(&fees).Error; err != nil {
		return nil, err
	}
	return append(orders, fees...), nil
}

func skillSessionFeeQuery(tx *gorm.DB, userID, key string) *gorm.DB {
	return tx.Model(&model.BillingOrder{}).Where("user_id = ? AND skill_session_key = ? AND task_id = '' AND status <> ?", userID, key, model.BillingStatusRefunded)
}

// SkillSessionFeeStatus 供报价使用。已退回的预留不抵扣下次首次使用。
func (r *Repository) SkillSessionFeeStatus(userID, key string) (model.BillingStatus, error) {
	if key == "" {
		return "", nil
	}
	var fee model.BillingOrder
	err := skillSessionFeeQuery(r.db, userID, key).Select("status").Limit(1).Find(&fee).Error
	return fee.Status, err
}

func reserveSealedSkillFeeOrder(tx *gorm.DB, order *model.BillingOrder) error {
	if order.SkillSessionKey != "" && order.TaskID != "" {
		// 两个提交可能在任一方冻结前同时报价，取得付款账户锁后再查一次。
		status, err := New(tx).SkillSessionFeeStatus(order.UserID, order.SkillSessionKey)
		if err != nil || status != "" {
			return err
		}
		if order.SealedSkillFeeOrder == nil {
			// 旧的并发预留刚好全部退款，不能按未含技能费的报价另开收费订单。
			return ErrBillingStateConflict
		}
	}
	if order.SealedSkillFeeOrder == nil {
		return nil
	}
	return reserveBillingOrder(tx, order.SealedSkillFeeOrder)
}

// 锁定本会话仍冻结的技能费。无会话的独立任务按原模型账单查找。
func sealedSkillFeeOrder(tx *gorm.DB, modelOrder model.BillingOrder) (*model.BillingOrder, error) {
	var orders []model.BillingOrder
	if modelOrder.TaskID == "" {
		return nil, nil
	}
	query := tx.Where("user_id = ? AND idempotency_key = ?", modelOrder.UserID, SealedSkillFeeIdempotencyKey(modelOrder.ID))
	if modelOrder.SkillSessionKey != "" {
		query = skillSessionFeeQuery(tx, modelOrder.UserID, modelOrder.SkillSessionKey)
	}
	if err := query.Clauses(clause.Locking{Strength: "UPDATE"}).Where("status = ?", model.BillingStatusReserved).Limit(1).Find(&orders).Error; err != nil {
		return nil, err
	}
	if len(orders) == 0 {
		return nil, nil
	}
	return &orders[0], nil
}

// settleSealedSkillFeeOrder 在模型账单结算的事务里按下单金额结算技能费，并写一条技能使用流水。
// 技能名、分成方和分成比例取结算时技能上的配置作为快照。
func settleSealedSkillFeeOrder(tx *gorm.DB, modelOrder model.BillingOrder) error {
	order, err := sealedSkillFeeOrder(tx, modelOrder)
	if err != nil || order == nil {
		return err
	}
	// 并发任务可能乱序完成，实收和分成应归属第一笔成功的模型订单。
	if key := SealedSkillFeeIdempotencyKey(modelOrder.ID); order.IdempotencyKey != key {
		if err := tx.Model(order).UpdateColumn("idempotency_key", key).Error; err != nil {
			return err
		}
	}
	if err := settleFixedBillingOrder(tx, *order, ""); err != nil {
		return err
	}
	var task model.Task
	if err := tx.Select("id", "input_json", "logical_model_id", "model").First(&task, "id = ?", modelOrder.TaskID).Error; err != nil {
		return err
	}
	var input struct {
		SealedSkillID        string `json:"sealedSkillId"`
		SealedSkillVersionID string `json:"sealedSkillVersionId"`
		Metadata             struct {
			Source string `json:"source"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal([]byte(task.InputJSON), &input); err != nil {
		return err
	}
	var skill model.Skill
	if err := tx.Select("id", "name", "share_partner", "share_basis_points").First(&skill, "id = ?", input.SealedSkillID).Error; err != nil {
		return err
	}
	source := "web"
	if input.Metadata.Source == "cli" {
		source = "cli"
	}
	return tx.Create(&model.SkillUsageRecord{
		ID: newRepositoryID(), SkillID: skill.ID, SkillName: skill.Name, SkillVersionID: input.SealedSkillVersionID,
		UserID: order.UserID, TaskID: task.ID, BillingOrderID: order.ID, LogicalModelID: task.LogicalModelID, ModelCode: task.Model, Source: source,
		FeeMicrocredits: order.AmountMicrocredits, SharePartner: skill.SharePartner, ShareBasisPoints: skill.ShareBasisPoints,
		ShareMicrocredits: order.AmountMicrocredits * skill.ShareBasisPoints / 10000, CreatedAt: time.Now(),
	}).Error
}

// 模型订单已改成 refunded。仍有其他请求待结算时保留共用预留，最后一个失败才退回。
func refundSealedSkillFeeOrder(tx *gorm.DB, modelOrder model.BillingOrder, errorText string) error {
	order, err := sealedSkillFeeOrder(tx, modelOrder)
	if err != nil || order == nil {
		return err
	}
	if modelOrder.SkillSessionKey != "" {
		var pending int64
		err := tx.Model(&model.BillingOrder{}).Where("user_id = ? AND skill_session_key = ? AND task_id <> '' AND status IN ?", modelOrder.UserID, modelOrder.SkillSessionKey, []model.BillingStatus{model.BillingStatusReserved, model.BillingStatusRunning, model.BillingStatusUncertain}).Count(&pending).Error
		if err != nil || pending > 0 {
			return err
		}
	}
	return refundBillingOrder(tx, *order, errorText)
}

// TaskHasSkillUsageRecord 判断任务的技能费是否已经结算过；一个任务只收一次技能费。
func (r *Repository) TaskHasSkillUsageRecord(taskID string) (bool, error) {
	var count int64
	err := r.db.Model(&model.SkillUsageRecord{}).Where("task_id = ?", taskID).Count(&count).Error
	return count > 0, err
}

// SealedSkills 返回用户可用的封装技能：已上架、公开或自己创建，按技能广场的排序权重排列。
func (r *Repository) SealedSkills(userID string) ([]model.Skill, error) {
	var skills []model.Skill
	err := r.db.Where("status = ? AND sealed = ? AND (is_private = ? OR owner_id = ?)", model.SkillStatusEnabled, true, false, userID).
		Order("sort_weight desc, updated_at desc, id").Find(&skills).Error
	return skills, err
}

type SkillUsageSummaryRow struct {
	SkillID           string `json:"skillId"`
	SkillName         string `json:"skillName"`
	SharePartner      string `json:"sharePartner"`
	ShareBasisPoints  int64  `json:"shareBasisPoints"`
	Calls             int64  `json:"calls"`
	FeeMicrocredits   int64  `json:"feeMicrocredits"`
	ShareMicrocredits int64  `json:"shareMicrocredits"`
}

// SkillUsageRecordRow 是后台明细的一行：流水本身加用户账号。
type SkillUsageRecordRow struct {
	model.SkillUsageRecord
	UserAccount string `json:"userAccount"`
}

// SkillUsageSummary 按技能、分成方和分成比例汇总 [from, until) 内结算的流水；月中改了分成配置会分成两行。
func (r *Repository) SkillUsageSummary(from, until time.Time) ([]SkillUsageSummaryRow, error) {
	rows := make([]SkillUsageSummaryRow, 0)
	err := r.db.Model(&model.SkillUsageRecord{}).
		Select("skill_id, MAX(skill_name) AS skill_name, share_partner, share_basis_points, COUNT(*) AS calls, SUM(fee_microcredits) AS fee_microcredits, SUM(share_microcredits) AS share_microcredits").
		Where("created_at >= ? AND created_at < ?", from, until).
		Group("skill_id, share_partner, share_basis_points").
		Order("fee_microcredits desc, skill_id, share_partner, share_basis_points").
		Scan(&rows).Error
	return rows, err
}

// SkillUsageRecords 分页列出 [from, until) 内结算的流水，可按技能筛选；limit 为 -1 时不分页（导出用）。
func (r *Repository) SkillUsageRecords(from, until time.Time, skillID string, limit, offset int) ([]SkillUsageRecordRow, int64, error) {
	query := r.db.Model(&model.SkillUsageRecord{}).Where("skill_usage_records.created_at >= ? AND skill_usage_records.created_at < ?", from, until)
	if skillID != "" {
		query = query.Where("skill_usage_records.skill_id = ?", skillID)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	rows := make([]SkillUsageRecordRow, 0)
	err := query.Select("skill_usage_records.*, COALESCE(users.username, '') AS user_account").
		Joins("LEFT JOIN users ON users.id = skill_usage_records.user_id").
		Order("skill_usage_records.created_at desc, skill_usage_records.id desc").
		Limit(limit).Offset(offset).Scan(&rows).Error
	return rows, total, err
}
