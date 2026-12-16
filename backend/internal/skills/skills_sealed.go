// 封装技能：正文只在服务端注入文本任务，用户按次付技能费；目录只给名称、简介、技能费、作者和封面。
package skills

import (
	"errors"

	"gorm.io/gorm"
	"yingce/backend/internal/kernel"
	"yingce/backend/internal/model"
)

type SealedSkillItem struct {
	SkillID         string `json:"skillId"`
	SkillName       string `json:"skillName"`
	Description     string `json:"description"`
	FeeMicrocredits int64  `json:"feeMicrocredits"`
	AuthorName      string `json:"authorName"`
	CoverURL        string `json:"coverUrl"`
}

// SealedSkills 返回当前用户可以直接在文本任务里使用的封装技能，不要求先加入技能库。
func (s *Service) SealedSkills(userID string) ([]SealedSkillItem, error) {
	if err := s.RequireSkillAccess(userID); err != nil {
		return nil, err
	}
	rows, err := s.repo.SealedSkills(userID)
	if err != nil {
		return nil, err
	}
	items, err := s.skillItems(userID, rows, false)
	if err != nil {
		return nil, err
	}
	result := make([]SealedSkillItem, 0, len(items))
	for _, item := range items {
		sealed := SealedSkillItem{SkillID: item.SkillID, SkillName: item.SkillName, Description: item.Description, FeeMicrocredits: item.FeeMicrocredits, AuthorName: item.EffectiveUser.Name}
		for _, media := range item.ShowcaseMedia {
			if media.Type == "image" {
				sealed.CoverURL = media.ShowcaseURL
				break
			}
		}
		result = append(result, sealed)
	}
	return result, nil
}

// UsableSealedSkill 返回用户此刻可以下单使用的封装技能：可见、已上架、已封装。
func (s *Service) UsableSealedSkill(userID, skillID string) (*model.Skill, error) {
	skill, err := s.visibleSkill(userID, skillID)
	if err != nil {
		return nil, err
	}
	if !skill.Sealed || skill.Status != skillStatusEnabled {
		return nil, kernel.BadAuthRequest("所选技能不是可用的封装技能")
	}
	return skill, nil
}

// OpenSealedSkill 按任务固化的版本读取封装技能的文本文件，只给服务端注入任务使用。
// 下单时已校验可用性；重试和执行沿用同一版本，不再按用户可见性过滤。
func (s *Service) OpenSealedSkill(skillID, versionID string) (*WritingSkillReader, error) {
	skill, err := s.repo.SkillAnyStatus(skillID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, kernel.BadAuthRequest("封装技能已删除，无法执行")
	}
	if err != nil {
		return nil, err
	}
	snapshot, err := s.skillPackageManifest(skill, versionID)
	if err != nil {
		return nil, err
	}
	return newWritingSkillReader(s, snapshot, versionID), nil
}
