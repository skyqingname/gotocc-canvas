package handler

import (
	"net/http"

	"yingce/backend/internal/service"

	"github.com/gin-gonic/gin"
)

// RegisterUserAPIKeyRoutes 注册登录用户管理自己 API 密钥的接口（浏览器会话鉴权）。
func RegisterUserAPIKeyRoutes(r *gin.RouterGroup, svc *service.Service) {
	r.GET("/api-keys", func(c *gin.Context) {
		user, err := currentUser(c, svc)
		if err != nil {
			failService(c, err)
			return
		}
		keys, err := svc.UserAPIKeys(user.ID)
		if err != nil {
			failService(c, err)
			return
		}
		ok(c, keys)
	})
	r.POST("/api-keys", func(c *gin.Context) {
		user, err := currentUser(c, svc)
		if err != nil {
			failService(c, err)
			return
		}
		var req service.UserAPIKeyCreateRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			fail(c, http.StatusBadRequest, err)
			return
		}
		key, err := svc.CreateUserAPIKey(user.ID, req)
		if err != nil {
			failService(c, err)
			return
		}
		ok(c, key)
	})
	r.DELETE("/api-keys/:id", func(c *gin.Context) {
		user, err := currentUser(c, svc)
		if err != nil {
			failService(c, err)
			return
		}
		if err := svc.DeleteUserAPIKey(user.ID, c.Param("id")); err != nil {
			failService(c, err)
			return
		}
		ok(c, gin.H{"ok": true})
	})
}
