// 管理端技能分成对账：按月汇总、分页明细和 CSV 导出。身份在 service 层通过 RequireAdmin 校验。
package handler

import (
	"net/http"

	"yingce/backend/internal/service"

	"github.com/gin-gonic/gin"
)

func registerAdminSkillUsageRoutes(r *gin.RouterGroup, svc *service.Service) {
	r.GET("/admin/skill-usage/summary", func(c *gin.Context) {
		user, err := currentUser(c, svc)
		if err != nil {
			failService(c, err)
			return
		}
		summary, err := svc.AdminSkillUsageSummary(user, c.Query("month"))
		if err != nil {
			failService(c, err)
			return
		}
		ok(c, summary)
	})

	r.GET("/admin/skill-usage/records", func(c *gin.Context) {
		user, err := currentUser(c, svc)
		if err != nil {
			failService(c, err)
			return
		}
		page, pageSize, err := parsePaginationQuery(c, 20)
		if err != nil {
			fail(c, http.StatusBadRequest, err)
			return
		}
		records, err := svc.AdminSkillUsageRecords(user, c.Query("month"), c.Query("skillId"), page, pageSize)
		if err != nil {
			failService(c, err)
			return
		}
		ok(c, records)
	})

	r.GET("/admin/skill-usage/export", func(c *gin.Context) {
		user, err := currentUser(c, svc)
		if err != nil {
			failService(c, err)
			return
		}
		data, err := svc.AdminSkillUsageCSV(user, c.Query("month"))
		if err != nil {
			failService(c, err)
			return
		}
		c.Header("Content-Disposition", "attachment; filename=skill-usage-"+c.Query("month")+".csv")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Data(http.StatusOK, "text/csv; charset=utf-8", data)
	})
}
