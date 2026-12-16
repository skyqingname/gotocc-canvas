package model

import "time"

// UserAPIKey 是用户为画布 CLI 和开放接口（/api/open/v1）建的密钥。
// 照 GoToCC 的做法明文保存，用户随时可以在设置页再次复制。
type UserAPIKey struct {
	ID         string     `json:"id" gorm:"primaryKey;size:36"`
	UserID     string     `json:"userId" gorm:"index;size:36"`
	Name       string     `json:"name" gorm:"size:80"`
	Key        string     `json:"key" gorm:"uniqueIndex;size:80"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
	CreatedAt  time.Time  `json:"createdAt"`
}

func (UserAPIKey) TableName() string { return "user_api_keys" }
