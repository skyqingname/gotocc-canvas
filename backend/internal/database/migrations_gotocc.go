package database

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"yingce/backend/internal/model"

	"gorm.io/gorm"
)

// gotoccSchemaMigration 记录 GoToCC 自有发行的迁移。自有序列独立编号，
// 不占用上游 schema_migrations 的版本号，并入上游新迁移时互不冲突。
type gotoccSchemaMigration schemaMigration

func (gotoccSchemaMigration) TableName() string { return "gotocc_schema_migrations" }

// .004 已将 Bridge 列记在主序列 130。保留该行、签名和执行顺序，
// 上游从 130 起仅在本仓库落库时顺延一位。迁移和启动校验使用同一份计划。
func withLegacyBridgeMigration(upstream []migration) []migration {
	legacy := migration{version: 130, name: "yingce_bridge_pending_upload_targets", checksum: "sha256:yingce-bridge-pending-upload-targets-v130-20261221", apply: func(tx *gorm.DB) error {
		if tx.Migrator().HasColumn(&model.BridgeJob{}, "PendingUploadsJSON") {
			return nil
		}
		return tx.Migrator().AddColumn(&model.BridgeJob{}, "PendingUploadsJSON")
	}}
	plan := make([]migration, 0, len(upstream)+1)
	for _, step := range upstream {
		if step.version >= legacy.version {
			step.version++
		}
		plan = append(plan, step)
		if step.version == legacy.version-1 {
			plan = append(plan, legacy)
		}
	}
	return plan
}

// gotoccSchemaMigrations 是自有发行的迁移序列，版本号从 1 递增，只追加不改写。
var gotoccSchemaMigrations = []migration{
	{version: 1, name: "sealed_skills", checksum: "sha256:gotocc-sealed-skills-v1-20261215", apply: migrateSealedSkills},
	// v2 原为画布旧 CLI API 密钥表；现已由内置本地连接桥接替代，保留记录签名兼容已有数据库。
	{version: 2, name: "user_api_keys", checksum: "sha256:gotocc-user-api-keys-v2-20261215", apply: func(tx *gorm.DB) error { return nil }},
	{version: 3, name: "sealed_skill_sessions", checksum: "sha256:gotocc-sealed-skill-sessions-v3-20261216", apply: migrateSealedSkillSessions},
	{version: 4, name: "media_parse_logs", checksum: "sha256:gotocc-media-parse-logs-v4-20261221", apply: func(tx *gorm.DB) error { return tx.AutoMigrate(&model.MediaParseLog{}) }},
}

func migrateSealedSkillSessions(tx *gorm.DB) error {
	orders := &model.BillingOrder{}
	m := tx.Migrator()
	if !m.HasColumn(orders, "SkillSessionKey") {
		if err := m.AddColumn(orders, "SkillSessionKey"); err != nil {
			return err
		}
	}
	for _, index := range []string{"idx_billing_skill_session", "idx_billing_skill_session_fee"} {
		if !m.HasIndex(orders, index) {
			if err := m.CreateIndex(orders, index); err != nil {
				return err
			}
		}
	}
	// 旧版按任务收费。同一会话保留一笔已付凭证，不改历史金额与分成。
	var after string
	for {
		var rows []struct{ ID, UserID, MembershipID, TaskID, SkillID, InputJSON string }
		if err := tx.Table("skill_usage_records AS u").
			Select("b.id, b.user_id, b.membership_id, u.task_id, u.skill_id, t.input_json").
			Joins("JOIN billing_orders AS b ON b.id = u.billing_order_id AND b.user_id = u.user_id").
			Joins("JOIN tasks AS t ON t.id = u.task_id").
			Where("b.id > ? AND b.status = ? AND b.task_id = ''", after, model.BillingStatusSettled).
			Order("b.id").Limit(100).Scan(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		for _, row := range rows {
			after = row.ID
			var input struct {
				Metadata struct {
					Source         string `json:"source"`
					ConversationID string `json:"conversationId"`
				} `json:"metadata"`
			}
			if json.Unmarshal([]byte(row.InputJSON), &input) != nil {
				continue
			}
			meta := input.Metadata
			if meta.Source == "cli" && meta.ConversationID == "" {
				meta.ConversationID = row.TaskID
			}
			key := model.SealedSkillSessionKey(row.UserID, row.MembershipID, meta.Source, meta.ConversationID, row.SkillID)
			if key == "" {
				continue
			}
			if err := tx.Model(orders).Where("id = ? AND NOT EXISTS (SELECT 1 FROM billing_orders WHERE skill_session_key = ? AND task_id = '' AND status <> 'refunded')", row.ID, key).
				UpdateColumn("skill_session_key", key).Error; err != nil {
				return err
			}
		}
	}
}

// migrateSealedSkills 为技能增加封装标记、技能费、分成方和分成比例，并建立技能费流水表。
// 新列都是 NOT NULL DEFAULT 零值：旧技能保持公开可读、不收技能费。
func migrateSealedSkills(tx *gorm.DB) error {
	for _, field := range []string{"Sealed", "FeeMicrocredits", "SharePartner", "ShareBasisPoints"} {
		if tx.Migrator().HasColumn(&model.Skill{}, field) {
			continue
		}
		if err := tx.Migrator().AddColumn(&model.Skill{}, field); err != nil {
			return err
		}
	}
	return tx.AutoMigrate(&model.SkillUsageRecord{})
}

func applyGotoccSchemaMigrations(tx *gorm.DB) error {
	if err := tx.AutoMigrate(&gotoccSchemaMigration{}); err != nil {
		return fmt.Errorf("初始化 GoToCC 迁移记录：%w", err)
	}
	for _, item := range gotoccSchemaMigrations {
		var record gotoccSchemaMigration
		err := tx.First(&record, "version = ?", item.version).Error
		if err == nil {
			if err := validateMigrationRecord(schemaMigration(record), item); err != nil {
				return err
			}
			continue
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err := item.apply(tx); err != nil {
			return fmt.Errorf("执行 GoToCC 迁移 %d（%s）：%w", item.version, item.name, err)
		}
		if err := tx.Create(&gotoccSchemaMigration{Version: item.version, Name: item.name, Checksum: item.checksum, AppliedAt: time.Now().UTC()}).Error; err != nil {
			return err
		}
	}
	return nil
}

// readGotoccSchemaStatus 填写自有序列的当前与期望版本，返回自有序列是否已全部执行且记录一致。
func readGotoccSchemaStatus(db *gorm.DB, status *SchemaStatus) (bool, error) {
	status.GotoccExpected = int64(len(gotoccSchemaMigrations))
	if !db.Migrator().HasTable(&gotoccSchemaMigration{}) {
		return status.GotoccExpected == 0, nil
	}
	if err := db.Model(&gotoccSchemaMigration{}).Select("COALESCE(MAX(version), 0)").Scan(&status.GotoccCurrent).Error; err != nil {
		return false, fmt.Errorf("读取 GoToCC 数据库结构版本：%w", err)
	}
	var count int64
	if err := db.Model(&gotoccSchemaMigration{}).Count(&count).Error; err != nil {
		return false, err
	}
	if count != status.GotoccExpected {
		return false, nil
	}
	for _, item := range gotoccSchemaMigrations {
		var row gotoccSchemaMigration
		if err := db.First(&row, "version = ?", item.version).Error; err != nil {
			return false, err
		}
		if err := validateMigrationRecord(schemaMigration(row), item); err != nil {
			return false, err
		}
	}
	return true, nil
}
