package repository

import "yingce/backend/internal/model"

// BillingOrdersForTask 返回任务名下的全部账单：挂任务 ID 的模型账单，以及按幂等键跟随模型账单的技能费账单。
func (r *Repository) BillingOrdersForTask(userID, taskID string) ([]model.BillingOrder, error) {
	var orders []model.BillingOrder
	if err := r.db.Where("user_id = ? AND task_id = ?", userID, taskID).Find(&orders).Error; err != nil {
		return nil, err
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
