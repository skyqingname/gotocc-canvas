package repository

import "yingce/backend/internal/model"

// BillingOrdersForTask 返回任务名下的全部账单（模型费与技能费各一笔）。
func (r *Repository) BillingOrdersForTask(userID, taskID string) ([]model.BillingOrder, error) {
	var orders []model.BillingOrder
	err := r.db.Where("user_id = ? AND task_id = ?", userID, taskID).Find(&orders).Error
	return orders, err
}
