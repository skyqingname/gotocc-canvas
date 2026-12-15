package app

// 后台技能分成对账：按月汇总、明细和导出封装技能的技能费流水。
// 月份按北京时间自然月切分，与后台支付订单、对账导出的时间口径一致。

import (
	"strings"
	"time"

	"yingce/backend/internal/model"
	"yingce/backend/internal/repository"
)

type (
	SkillUsageSummaryRow = repository.SkillUsageSummaryRow
	SkillUsageRecordRow  = repository.SkillUsageRecordRow
)

type SkillUsageTotals struct {
	Calls             int64 `json:"calls"`
	FeeMicrocredits   int64 `json:"feeMicrocredits"`
	ShareMicrocredits int64 `json:"shareMicrocredits"`
}

type SkillUsageSummary struct {
	Month  string                 `json:"month"`
	Items  []SkillUsageSummaryRow `json:"items"`
	Totals SkillUsageTotals       `json:"totals"`
}

type SkillUsageRecordPage struct {
	Items []SkillUsageRecordRow `json:"items"`
	Total int64                 `json:"total"`
}

const skillUsageMaxPageSize = 100

func skillUsageMonthRange(month string) (time.Time, time.Time, error) {
	start, err := time.ParseInLocation("2006-01", strings.TrimSpace(month), paymentBillLocation)
	if err != nil {
		return time.Time{}, time.Time{}, BadAuthRequest("月份格式必须为 YYYY-MM")
	}
	return start.UTC(), start.AddDate(0, 1, 0).UTC(), nil
}

func (s *Service) AdminSkillUsageSummary(actor *model.User, month string) (*SkillUsageSummary, error) {
	if err := s.RequireAdmin(actor); err != nil {
		return nil, err
	}
	from, until, err := skillUsageMonthRange(month)
	if err != nil {
		return nil, err
	}
	rows, err := s.repo.SkillUsageSummary(from, until)
	if err != nil {
		return nil, err
	}
	summary := &SkillUsageSummary{Month: from.In(paymentBillLocation).Format("2006-01"), Items: rows}
	for _, row := range rows {
		summary.Totals.Calls += row.Calls
		summary.Totals.FeeMicrocredits += row.FeeMicrocredits
		summary.Totals.ShareMicrocredits += row.ShareMicrocredits
	}
	return summary, nil
}

func (s *Service) AdminSkillUsageRecords(actor *model.User, month, skillID string, page, pageSize int) (*SkillUsageRecordPage, error) {
	if err := s.RequireAdmin(actor); err != nil {
		return nil, err
	}
	if pageSize > skillUsageMaxPageSize {
		return nil, BadAuthRequest("每页最多 100 条")
	}
	from, until, err := skillUsageMonthRange(month)
	if err != nil {
		return nil, err
	}
	rows, total, err := s.repo.SkillUsageRecords(from, until, strings.TrimSpace(skillID), pageSize, (page-1)*pageSize)
	if err != nil {
		return nil, err
	}
	return &SkillUsageRecordPage{Items: rows, Total: total}, nil
}

// AdminSkillUsageCSV 导出整月流水，UTF-8 带 BOM，Excel 直接打开；积分按 6 位小数去尾零，时间为北京时间。
func (s *Service) AdminSkillUsageCSV(actor *model.User, month string) ([]byte, error) {
	if err := s.RequireAdmin(actor); err != nil {
		return nil, err
	}
	from, until, err := skillUsageMonthRange(month)
	if err != nil {
		return nil, err
	}
	records, _, err := s.repo.SkillUsageRecords(from, until, "", -1, 0)
	if err != nil {
		return nil, err
	}
	rows := [][]string{{"时间", "技能", "分成方", "用户", "模型", "来源", "技能费(积分)", "分成比例", "分成金额(积分)", "任务ID"}}
	for _, record := range records {
		rows = append(rows, []string{
			paymentCSVTime(&record.CreatedAt), record.SkillName, record.SharePartner, record.UserAccount, record.ModelCode, record.Source,
			paymentDecimal(record.FeeMicrocredits, 6, true), paymentDecimal(record.ShareBasisPoints, 2, true) + "%",
			paymentDecimal(record.ShareMicrocredits, 6, true), paymentCSVIdentifier(record.TaskID),
		})
	}
	return paymentCSV(rows)
}
