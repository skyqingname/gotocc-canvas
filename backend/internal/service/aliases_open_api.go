package service

import "yingce/backend/internal/app"

// 用户 API 密钥与画布开放接口（/api/open/v1）的 HTTP 入参/出参。
type (
	UserAPIKeyCreateRequest = app.UserAPIKeyCreateRequest
	OpenTextRequest         = app.OpenTextRequest
)

const UserAPIKeyPrefix = app.UserAPIKeyPrefix
