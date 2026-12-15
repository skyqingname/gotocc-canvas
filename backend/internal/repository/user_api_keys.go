package repository

import (
	"time"

	"yingce/backend/internal/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (r *Repository) UserAPIKeys(userID string) ([]model.UserAPIKey, error) {
	var keys []model.UserAPIKey
	err := r.db.Where("user_id = ?", userID).Order("created_at DESC").Find(&keys).Error
	return keys, err
}

func (r *Repository) CreateUserAPIKey(key *model.UserAPIKey) error {
	return r.db.Create(key).Error
}

// DeleteUserAPIKey 只删除属于该用户的密钥；不存在或不属于该用户时返回 gorm.ErrRecordNotFound。
func (r *Repository) DeleteUserAPIKey(userID, id string) error {
	result := r.db.Where("id = ? AND user_id = ?", id, userID).Delete(&model.UserAPIKey{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// UserAPIKeyByKey 按密钥原文查找。key 是 SQL 关键字，列名必须带引号。
func (r *Repository) UserAPIKeyByKey(key string) (*model.UserAPIKey, error) {
	var item model.UserAPIKey
	if err := r.db.Where(clause.Eq{Column: clause.Column{Name: "key"}, Value: key}).First(&item).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

// TouchUserAPIKey 记录最近使用时间。CLI 轮询任务很频繁，同一分钟内不重复写。
func (r *Repository) TouchUserAPIKey(id string, now time.Time) error {
	return r.db.Model(&model.UserAPIKey{}).
		Where("id = ? AND (last_used_at IS NULL OR last_used_at < ?)", id, now.Add(-time.Minute)).
		Update("last_used_at", now).Error
}
