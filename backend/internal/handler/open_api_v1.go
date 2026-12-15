package handler

import (
	"net/http"
	"strings"
	"time"

	"yingce/backend/internal/model"
	"yingce/backend/internal/service"

	"github.com/gin-gonic/gin"
)

const openAPIUserKey = "canvas.open_api_user"

// RegisterOpenV1Routes 注册画布开放接口 /api/open/v1。只认用户 API 密钥（Authorization: Bearer hb-...），
// 不读浏览器登录 Cookie；供画布 CLI 和本地 Agent 调用封装技能。
func RegisterOpenV1Routes(api *gin.RouterGroup, svc *service.Service) {
	open := api.Group("/open/v1")
	open.Use(requireUserAPIKey(svc))
	open.GET("/models", func(c *gin.Context) {
		models, err := svc.OpenTextModels(openAPIUser(c))
		if err != nil {
			failService(c, err)
			return
		}
		ok(c, models)
	})
	open.GET("/skills", func(c *gin.Context) {
		skills, err := svc.SealedSkills(openAPIUser(c).ID)
		if err != nil {
			failService(c, err)
			return
		}
		ok(c, skills)
	})
	open.POST("/text", func(c *gin.Context) {
		user := openAPIUser(c)
		// 与网页提交任务同一套频控和请求体上限。
		policy, available := loadRuntimePolicy(c, svc)
		if !available || !enforceRateLimit(c, "tasks:"+user.ID, policy.Request.TaskCreatePerMinute, time.Minute) {
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<20)
		var req service.OpenTextRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			fail(c, http.StatusBadRequest, err)
			return
		}
		created, err := svc.CreateOpenTextTask(user, req, TraceID(c), RequestID(c))
		if err != nil {
			fail(c, http.StatusBadRequest, err)
			return
		}
		ok(c, created)
	})
	open.GET("/tasks/:id", func(c *gin.Context) {
		task, err := svc.OpenTask(openAPIUser(c).ID, c.Param("id"))
		if err != nil {
			failService(c, err)
			return
		}
		ok(c, task)
	})
}

// requireUserAPIKey 把 Bearer 密钥解析成启用中的用户，放进请求上下文。
func requireUserAPIKey(svc *service.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		key, found := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
		if !found || !strings.HasPrefix(key, service.UserAPIKeyPrefix) {
			failService(c, service.Unauthorized("请在 Authorization 请求头中携带 Bearer "+service.UserAPIKeyPrefix+" 开头的 API 密钥"))
			c.Abort()
			return
		}
		user, err := svc.UserForAPIKey(key)
		if err != nil {
			failService(c, err)
			c.Abort()
			return
		}
		c.Set(openAPIUserKey, user)
		c.Next()
	}
}

func openAPIUser(c *gin.Context) *model.User {
	return c.MustGet(openAPIUserKey).(*model.User)
}
