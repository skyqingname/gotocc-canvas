package app

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"yingce/backend/internal/model"

	"gorm.io/gorm"
)

// UserAPIKeyPrefix 是画布用户 API 密钥的前缀，开放接口只认这个前缀的 Bearer 密钥。
const UserAPIKeyPrefix = "hb-"

type UserAPIKeyCreateRequest struct {
	Name string `json:"name"`
}

func (s *Service) UserAPIKeys(userID string) ([]model.UserAPIKey, error) {
	return s.repo.UserAPIKeys(userID)
}

func (s *Service) CreateUserAPIKey(userID string, req UserAPIKeyCreateRequest) (*model.UserAPIKey, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, BadAuthRequest("请填写密钥名称")
	}
	if utf8.RuneCountInString(name) > 80 {
		return nil, BadAuthRequest("密钥名称最多 80 个字")
	}
	key := &model.UserAPIKey{ID: newID(), UserID: userID, Name: name, Key: UserAPIKeyPrefix + randomToken(), CreatedAt: time.Now().UTC()}
	if err := s.repo.CreateUserAPIKey(key); err != nil {
		return nil, err
	}
	return key, nil
}

func (s *Service) DeleteUserAPIKey(userID, id string) error {
	err := s.repo.DeleteUserAPIKey(userID, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return NotFound("密钥不存在")
	}
	return err
}

// UserForAPIKey 把开放接口的 Bearer 密钥解析成用户：账号须为启用状态，并记录密钥最近使用时间。
func (s *Service) UserForAPIKey(key string) (*model.User, error) {
	item, err := s.repo.UserAPIKeyByKey(key)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, Unauthorized("API 密钥无效或已删除")
	}
	if err != nil {
		return nil, err
	}
	user, err := s.repo.User(item.UserID)
	if err != nil {
		return nil, err
	}
	if user.Status != model.UserStatusActive {
		return nil, Forbidden("该账号已被禁用")
	}
	if err := s.repo.TouchUserAPIKey(item.ID, time.Now().UTC()); err != nil {
		return nil, err
	}
	return user, nil
}
