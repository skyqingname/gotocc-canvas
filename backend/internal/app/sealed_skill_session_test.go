package app

import (
	"fmt"
	"testing"
	"time"

	"yingce/backend/internal/model"
)

// 使用真实队列和账户事务，控制订单的完成顺序，覆盖两个请求在首次结算前都已提交。
func TestSealedSkillSessionSharedReservation(t *testing.T) {
	svc, db := newTeamTextTestService(t)
	if err := db.AutoMigrate(&model.SkillUsageRecord{}); err != nil {
		t.Fatal(err)
	}
	skillAdministratorFixture(t, db, "author")
	install := func(name string) string {
		t.Helper()
		body := []byte("---\nname: " + name + "\ndescription: 测试\n---\n# " + name + "\n回复用户")
		skill, err := svc.InstallSkillUpload("author", "markdown", multipartFileHeader(t, "SKILL.md", "text/markdown", body), SkillInstallRequest{Name: name, Description: "测试", Tag: "drama"})
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Model(&model.Skill{}).Where("id = ?", skill.SkillID).Updates(map[string]any{"sealed": true, "fee_microcredits": 7, "share_basis_points": 5000}).Error; err != nil {
			t.Fatal(err)
		}
		return skill.SkillID
	}
	skillID := install("session-a")
	other := install("session-b")
	request := func(conversation, skill string) CreateTaskRequest {
		req := creationTextRequest()
		req.Operation = "text"
		req.Input["metadata"] = map[string]any{"source": "create-page", "conversationId": conversation}
		req.Input[sealedSkillInputKey] = skill
		req.Input[sealedSkillSessionInputKey] = "client-forgery"
		return req
	}
	submit := func(conversation, skill string) *model.BillingOrder {
		t.Helper()
		task, err := svc.CreateTask("user", request(conversation, skill))
		if err != nil {
			t.Fatal(err)
		}
		saved, err := svc.repo.TaskForUser("user", task.ID)
		if err != nil {
			t.Fatal(err)
		}
		order, err := svc.repo.BillingOrder(saved.BillingOrderID)
		if err != nil || order.SkillSessionKey != model.SealedSkillSessionKey("user", "", "create-page", conversation, skill) {
			t.Fatalf("bad session: %v", err)
		}
		return order
	}
	checkQuote := func(userID, teamID, conversation, skill, wantStatus string, wantFee int64) {
		t.Helper()
		quote, err := svc.SealedSkillFeeQuote(userID, teamID, conversation, skill)
		if err != nil || quote["status"] != wantStatus || quote["feeMicrocredits"] != wantFee {
			t.Fatalf("quote %v %v, want %s/%d", quote, err, wantStatus, wantFee)
		}
	}
	closeOrder := func(order *model.BillingOrder, success bool) {
		t.Helper()
		var err error
		status := model.TaskStatusFailed
		if success {
			status = model.TaskStatusSucceeded
			err = svc.repo.SettleBillingOrder(order.ID, "")
		} else {
			err = svc.repo.RefundBillingOrder(order.ID, "测试失败")
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Model(&model.Task{}).Where("id = ?", order.TaskID).Update("status", status).Error; err != nil {
			t.Fatal(err)
		}
	}
	checkBalance := func(held, spent int64) {
		t.Helper()
		var account model.CreditAccount
		if err := db.Where("user_id = ?", "user").First(&account).Error; err != nil || account.ReservedMicrocredits != held || account.AvailableMicrocredits != 8000-held-spent {
			t.Fatalf("unexpected available/held: %d/%d %v", account.AvailableMicrocredits, account.ReservedMicrocredits, err)
		}
	}
	checkQuote("user", "", "one", skillID, "", 7)
	first := submit("one", skillID)
	checkQuote("user", "", "one", skillID, "reserved", 0)
	second := submit("one", skillID)
	checkBalance(207, 0)
	closeOrder(first, false)
	checkBalance(107, 0)
	closeOrder(second, true)
	checkBalance(0, 107)
	checkQuote("user", "", "one", skillID, "settled", 0)
	checkQuote("worker", "", "one", skillID, "", 7)
	checkQuote("user", "team", "one", skillID, "", 7)
	checkQuote("user", "", "one", other, "", 7)
	checkQuote("user", "", "two", skillID, "", 7)
	if _, err := svc.SealedSkillFeeQuote("user", "foreign", "one", skillID); err == nil {
		t.Fatal("foreign team fee visible")
	}
	orders, err := svc.repo.BillingOrdersForTask("user", second.TaskID)
	if err != nil || len(orders) != 2 {
		t.Fatalf("fee did not follow first success: %d %v", len(orders), err)
	}
	// 同一会话切换技能再切回，失败的后续任务不影响已结算凭证。
	closeOrder(submit("one", other), true)
	closeOrder(submit("one", skillID), false)
	closeOrder(submit("one", skillID), true)
	checkBalance(0, 314)
	a, b := submit("two", skillID), submit("two", skillID)
	closeOrder(a, false)
	closeOrder(b, false)
	checkBalance(0, 314)
	checkQuote("user", "", "two", skillID, "", 7)
	// 两个请求均成功，后提交的先完成。
	a, b = submit("two", skillID), submit("two", skillID)
	closeOrder(b, true)
	closeOrder(a, true)
	checkBalance(0, 521)
	var records []model.SkillUsageRecord
	if err := db.Order("created_at").Find(&records).Error; err != nil || len(records) != 3 || records[0].TaskID != second.TaskID || records[2].TaskID != b.TaskID {
		t.Fatalf("unexpected revenue records: %+v %v", records, err)
	}
	for _, r := range records {
		if r.FeeMicrocredits != 7 || r.ShareMicrocredits != 3 {
			t.Fatal("wrong revenue share")
		}
	}

	// 团队首次使用及后续报价以该成员独立账户为准，个人会话不抵扣。
	for i, expected := range []int64{57, 50} {
		req := request("one", skillID)
		req.IdempotencyKey = fmt.Sprintf("team-%d", i)
		value, err := svc.TeamWorkspaceTask("worker", "team", req, true)
		if err != nil || value.(map[string]int64)["maxChargeMicrocredits"] != expected {
			t.Fatalf("team quote: %v %v", value, err)
		}
		req.MaxChargeMicrocredits = &expected
		v, err := svc.TeamWorkspaceTask("worker", "team", req, false)
		if err != nil {
			t.Fatal(err)
		}
		task, err := svc.repo.TaskForUser(model.TeamContentKey("team"), v.(*model.Task).ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := svc.repo.SettleBillingOrder(task.BillingOrderID, ""); err != nil {
			t.Fatal(err)
		}
	}
	checkQuote("worker", "team", "one", skillID, "settled", 0)
	checkQuote("worker", "", "one", skillID, "", 7)
	totals, err := svc.repo.SkillUsageSummary(time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
	if err != nil || len(totals) != 2 {
		t.Fatalf("usage summary: %v %v", totals, err)
	}

	// 两个提交同时按首次报价。第二个请求持有过期报价，仍然只能冻结一次技能费。
	key := model.SealedSkillSessionKey("user", "", "create-page", "stale", skillID)
	for _, id := range []string{"p1", "p2"} {
		order := &model.BillingOrder{ID: id, UserID: "user", TaskID: id, SkillSessionKey: key, IdempotencyKey: "task:" + id, AmountMicrocredits: 100, Status: model.BillingStatusReserved,
			SealedSkillFeeOrder: &model.BillingOrder{ID: "fee-" + id, UserID: "user", SkillSessionKey: key, IdempotencyKey: "skill:" + id, AmountMicrocredits: 7, Status: model.BillingStatusReserved}}
		if err := svc.repo.ReserveBillingOrder(order); err != nil {
			t.Fatal(err)
		}
	}
	checkBalance(207, 521)
	for _, id := range []string{"p1", "p2"} {
		if err := svc.repo.RefundBillingOrder(id, "测试清理"); err != nil {
			t.Fatal(err)
		}
	}
	checkBalance(0, 521)
}
