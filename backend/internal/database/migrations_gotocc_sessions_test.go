package database

import (
	"fmt"
	"os"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"yingce/backend/internal/model"
)

func TestSealedSkillSessionsMigration(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	verifySealedSkillSessionsMigration(t, db)
}

func TestSealedSkillSessionsMigrationPostgres(t *testing.T) {
	dsn := os.Getenv("CANVAS_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set CANVAS_TEST_POSTGRES_DSN to an isolated test database")
	}
	base, err := Open(Config{Driver: "postgres", DSN: dsn})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := base.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	schema := fmt.Sprintf("skill_session_%d", time.Now().UnixNano())
	if err := base.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := base.Exec("DROP SCHEMA " + schema + " CASCADE").Error; err != nil {
			t.Error(err)
		}
	}()
	dsn, err = postgresDSNWithSearchPath(dsn, schema)
	if err != nil {
		t.Fatal(err)
	}
	db, err := Open(Config{Driver: "postgres", DSN: dsn})
	if err != nil {
		t.Fatal(err)
	}
	isolated, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer isolated.Close()
	verifySealedSkillSessionsMigration(t, db)
}

func verifySealedSkillSessionsMigration(t *testing.T, db *gorm.DB) {
	t.Helper()
	// 升级旧表，两个同会话已结算订单只需一笔作为凭证。退款不抵扣。
	for _, statement := range []string{
		"CREATE TABLE billing_orders (id TEXT PRIMARY KEY,user_id TEXT,membership_id TEXT,task_id TEXT,status TEXT,actual_amount_microcredits INTEGER)",
		"CREATE TABLE skill_usage_records (billing_order_id TEXT,user_id TEXT,task_id TEXT,skill_id TEXT)",
		"CREATE TABLE tasks (id TEXT PRIMARY KEY,input_json TEXT)",
		`INSERT INTO tasks VALUES ('t1','{"metadata":{"source":"create-page","conversationId":"conv"}}'),('t2','{"metadata":{"source":"create-page","conversationId":"conv"}}'),('t3','{"metadata":{"source":"cli"}}')`,
		`INSERT INTO billing_orders VALUES ('a','user','','','settled',7),('b','user','','','settled',7),('c','user','','','settled',7),('d','user','','','refunded',0)`,
		`INSERT INTO skill_usage_records VALUES ('a','user','t1','skill'),('b','user','t2','skill'),('c','user','t3','skill'),('d','user','t2','other')`,
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := db.Transaction(migrateSealedSkillSessions); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		source, conversation, skill string
		count                       int64
	}{{"create-page", "conv", "skill", 1}, {"cli", "t3", "skill", 1}, {"create-page", "conv", "other", 0}} {
		var count int64
		key := model.SealedSkillSessionKey("user", "", tc.source, tc.conversation, tc.skill)
		if err := db.Table("billing_orders").Where("skill_session_key = ?", key).Count(&count).Error; err != nil || count != tc.count {
			t.Fatalf("fee count %d %v", count, err)
		}
	}
	var sum int64
	if err := db.Table("billing_orders").Select("SUM(actual_amount_microcredits)").Scan(&sum).Error; err != nil || sum != 21 {
		t.Fatalf("changed historical amounts: %d %v", sum, err)
	}
	key := model.SealedSkillSessionKey("user", "", "create-page", "conv", "skill")
	if err := db.Exec("INSERT INTO billing_orders (id,task_id,status,skill_session_key) VALUES ('dup','','reserved',?)", key).Error; err == nil {
		t.Fatal("duplicate hold allowed")
	}
}
