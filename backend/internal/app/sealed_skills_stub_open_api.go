package app

// 桩文件：只为让 B 组（API 密钥 + 开放接口）工作树单独编译。
// SealedSkills 及其返回结构由 A 组（封装技能）实现，合并时删除本文件。

type SealedSkillView struct {
	SkillID         string `json:"skillId"`
	SkillName       string `json:"skillName"`
	Description     string `json:"description"`
	FeeMicrocredits int64  `json:"feeMicrocredits"`
	AuthorName      string `json:"authorName"`
	CoverURL        string `json:"coverUrl,omitempty"`
}

func (s *Service) SealedSkills(userID string) ([]SealedSkillView, error) {
	return []SealedSkillView{}, nil
}
