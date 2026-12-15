package database

import (
	"errors"
	"fmt"
	"time"

	"yingce/backend/internal/model"

	"gorm.io/gorm"
)

// gotoccSchemaMigration 记录 GoToCC 自有发行的迁移。自有序列独立编号，
// 不占用上游 schema_migrations 的版本号，并入上游新迁移时互不冲突。
type gotoccSchemaMigration schemaMigration

func (gotoccSchemaMigration) TableName() string { return "gotocc_schema_migrations" }

// gotoccSchemaMigrations 是自有发行的迁移序列，版本号从 1 递增，只追加不改写。
var gotoccSchemaMigrations = []migration{
	{version: 1, name: "sealed_skills", checksum: "sha256:gotocc-sealed-skills-v1-20261215", apply: migrateSealedSkills},
	{version: 2, name: "user_api_keys", checksum: "sha256:gotocc-user-api-keys-v2-20261215", apply: func(tx *gorm.DB) error { return tx.AutoMigrate(&model.UserAPIKey{}) }},
}

// migrateSealedSkills 为技能增加封装标记、技能费、分成方和分成比例，并建立技能费流水表。
// 新列都是 NOT NULL DEFAULT 零值：旧技能保持公开可读、不收技能费。
func migrateSealedSkills(tx *gorm.DB) error {
	for _, field := range []string{"Sealed", "FeeMicrocredits", "SharePartner", "ShareBasisPoints"} {
		if tx.Migrator().HasColumn(&model.Skill{}, field) {
			continue
		}
		if err := tx.Migrator().AddColumn(&model.Skill{}, field); err != nil {
			return err
		}
	}
	return tx.AutoMigrate(&model.SkillUsageRecord{})
}

func applyGotoccSchemaMigrations(tx *gorm.DB) error {
	if err := tx.AutoMigrate(&gotoccSchemaMigration{}); err != nil {
		return fmt.Errorf("初始化 GoToCC 迁移记录：%w", err)
	}
	for _, item := range gotoccSchemaMigrations {
		var record gotoccSchemaMigration
		err := tx.First(&record, "version = ?", item.version).Error
		if err == nil {
			if err := validateMigrationRecord(schemaMigration(record), item); err != nil {
				return err
			}
			continue
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err := item.apply(tx); err != nil {
			return fmt.Errorf("执行 GoToCC 迁移 %d（%s）：%w", item.version, item.name, err)
		}
		if err := tx.Create(&gotoccSchemaMigration{Version: item.version, Name: item.name, Checksum: item.checksum, AppliedAt: time.Now().UTC()}).Error; err != nil {
			return err
		}
	}
	return nil
}

// readGotoccSchemaStatus 填写自有序列的当前与期望版本，返回自有序列是否已全部执行且记录一致。
func readGotoccSchemaStatus(db *gorm.DB, status *SchemaStatus) (bool, error) {
	status.GotoccExpected = int64(len(gotoccSchemaMigrations))
	if !db.Migrator().HasTable(&gotoccSchemaMigration{}) {
		return status.GotoccExpected == 0, nil
	}
	if err := db.Model(&gotoccSchemaMigration{}).Select("COALESCE(MAX(version), 0)").Scan(&status.GotoccCurrent).Error; err != nil {
		return false, fmt.Errorf("读取 GoToCC 数据库结构版本：%w", err)
	}
	var count int64
	if err := db.Model(&gotoccSchemaMigration{}).Count(&count).Error; err != nil {
		return false, err
	}
	if count != status.GotoccExpected {
		return false, nil
	}
	for _, item := range gotoccSchemaMigrations {
		var row gotoccSchemaMigration
		if err := db.First(&row, "version = ?", item.version).Error; err != nil {
			return false, err
		}
		if err := validateMigrationRecord(schemaMigration(row), item); err != nil {
			return false, err
		}
	}
	return true, nil
}
