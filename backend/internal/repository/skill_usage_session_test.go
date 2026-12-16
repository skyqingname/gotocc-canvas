package repository

import (
	"fmt"
	"sync"
	"testing"

	"yingce/backend/internal/model"
)

func TestSealedSkillConcurrentBillingPostgres(t *testing.T) {
	db := newBillingTerminalDB(t, "postgres")
	if err := db.AutoMigrate(&model.SkillUsageRecord{}, &model.Skill{}); err != nil {
		t.Fatal(err)
	}
	repo := New(db)
	if err := db.Create(&model.CreditAccount{UserID: "user", AvailableMicrocredits: 1000}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Skill{ID: "skill", Name: "test"}).Error; err != nil {
		t.Fatal(err)
	}
	const n = 6
	orders := make([]model.BillingOrder, n)
	key := model.SealedSkillSessionKey("user", "", "create-page", "conv", "skill")
	for i := range orders {
		id := fmt.Sprintf("model-%d", i)
		if err := db.Create(&model.Task{ID: id, UserID: "user", BillingOrderID: id, InputJSON: `{"sealedSkillId":"skill","sealedSkillVersionId":"one"}`}).Error; err != nil {
			t.Fatal(err)
		}
		orders[i] = model.BillingOrder{ID: id, UserID: "user", TaskID: id, SkillSessionKey: key, IdempotencyKey: "task:" + id, BillingMode: "fixed_request", AmountMicrocredits: 100, Status: model.BillingStatusReserved,
			SealedSkillFeeOrder: &model.BillingOrder{ID: "fee-" + id, UserID: "user", SkillSessionKey: key, IdempotencyKey: SealedSkillFeeIdempotencyKey(id), BillingMode: "fixed_request", AmountMicrocredits: 7, Status: model.BillingStatusReserved}}
	}
	run := func(operation func(int) error) {
		t.Helper()
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range orders {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				if err := operation(i); err != nil {
					t.Errorf("request %d: %v", i, err)
				}
			}()
		}
		close(start)
		wg.Wait()
		if t.Failed() {
			t.FailNow()
		}
	}
	check := func(available, held int64) {
		t.Helper()
		var account model.CreditAccount
		if err := db.Where("user_id = ?", "user").First(&account).Error; err != nil || account.AvailableMicrocredits != available || account.ReservedMicrocredits != held {
			t.Fatalf("balance %d/%d %v", account.AvailableMicrocredits, account.ReservedMicrocredits, err)
		}
	}
	run(func(i int) error { return repo.ReserveBillingOrder(&orders[i]) })
	check(393, 607)
	run(func(i int) error {
		if i%2 == 0 {
			return repo.RefundBillingOrder(orders[i].ID, "failed")
		}
		return repo.SettleBillingOrder(orders[i].ID, "")
	})
	check(693, 0)
	var rows []model.SkillUsageRecord
	if err := db.Find(&rows).Error; err != nil || len(rows) != 1 || rows[0].FeeMicrocredits != 7 {
		t.Fatalf("wrong fee records %v %v", rows, err)
	}
	charged, err := repo.BillingOrdersForTask("user", rows[0].TaskID)
	if err != nil || len(charged) != 2 || charged[0].Status != model.BillingStatusSettled || charged[1].Status != model.BillingStatusSettled {
		t.Fatalf("fee not attributed to a successful task: %v", err)
	}
}
