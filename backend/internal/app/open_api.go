package app

import (
	"encoding/json"
	"errors"
	"strings"

	"yingce/backend/internal/model"

	"gorm.io/gorm"
)

// 画布开放接口（/api/open/v1）的读写模型。CLI 用用户 API 密钥调用，
// 只提供封装技能的文本生成，任务仍走网页同一条 CreateTask 准入、计费和 worker 执行链路。

// OpenTextModel 是开放接口列出的文本模型。网页创作页的文本模型来自系统渠道目录
// （/model-catalog），任务按 channelId + 模型代码提交，没有 logicalModelId；
// 这里沿用同一份目录，id 是系统渠道模型 ID，code 是模型代码。价格取第一个有效价格档，
// 与网页 modelCosts 的标量价格同源，已按用户分组换算。
type OpenTextModel struct {
	ID                      string `json:"id"`
	Code                    string `json:"code"`
	Name                    string `json:"name"`
	BillingMode             string `json:"billingMode"`
	UnitPriceMicrocredits   int64  `json:"unitPriceMicrocredits"`
	InputPriceMicrocredits  int64  `json:"inputPriceMicrocredits"`
	OutputPriceMicrocredits int64  `json:"outputPriceMicrocredits"`
	channelID               string
}

type OpenTextMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type OpenTextRequest struct {
	conversationID string            // 仅从当前用户已成功的任务继承，开放接口不接受客户端传入。
	Model          string            `json:"model"`
	Skill          string            `json:"skill"`
	Input          string            `json:"input"`
	History        []OpenTextMessage `json:"history"`
	PreviousTaskID string            `json:"previousTaskId"`
}

type OpenTextTaskCreated struct {
	TaskID string           `json:"taskId"`
	Status model.TaskStatus `json:"status"`
}

type OpenTaskView struct {
	ID                  string           `json:"id"`
	Status              model.TaskStatus `json:"status"`
	Text                string           `json:"text"`
	Error               string           `json:"error"`
	ChargedMicrocredits int64            `json:"chargedMicrocredits"`
}

// OpenTextModels 复用网页取模型目录的后端逻辑（用户分组可见渠道、启用模型、有效价格档），只保留可用的文本模型。
func (s *Service) OpenTextModels(user *model.User) ([]OpenTextModel, error) {
	access, err := s.userGroupAccessForUser(user)
	if err != nil {
		return nil, err
	}
	channels, err := s.publicSystemChannelCatalog(access, nil)
	if err != nil {
		return nil, err
	}
	models := []OpenTextModel{}
	for _, channel := range channels {
		for _, item := range channel.Models {
			if normalizeCapability(item.Capability) != "text" || !item.Available {
				continue
			}
			tier := item.PriceTiers[0]
			models = append(models, OpenTextModel{
				ID: item.ID, Code: item.ModelKey, Name: firstNonEmpty(item.DisplayName, item.ModelKey),
				BillingMode: tier.BillingMode, UnitPriceMicrocredits: tier.UnitPriceMicrocredits,
				InputPriceMicrocredits: tier.InputTokenPriceMicrocredits, OutputPriceMicrocredits: tier.OutputTokenPriceMicrocredits,
				channelID: channel.ID,
			})
		}
	}
	return models, nil
}

// openTextModel 按模型 ID 或模型代码选模型；代码在多个渠道重名时要求改用 ID。
func (s *Service) openTextModel(user *model.User, value string) (*OpenTextModel, error) {
	models, err := s.OpenTextModels(user)
	if err != nil {
		return nil, err
	}
	value = strings.TrimSpace(value)
	var matched []OpenTextModel
	for _, item := range models {
		if item.ID == value {
			return &item, nil
		}
		if item.Code == value {
			matched = append(matched, item)
		}
	}
	switch len(matched) {
	case 0:
		return nil, BadAuthRequest("模型不存在或当前账号不可用：" + value)
	case 1:
		return &matched[0], nil
	default:
		return nil, BadAuthRequest("模型代码 " + value + " 对应多个模型，请改用模型 ID")
	}
}

// 续聊只拼接用户可见的问答。任务已带上之前的历史，不需要递归回查整条任务链。
func (s *Service) continueOpenText(userID string, req *OpenTextRequest) error {
	if len(req.History) > 0 {
		return BadAuthRequest("续聊时请勿同时传入 history")
	}
	task, err := s.repo.TaskForUser(userID, strings.TrimSpace(req.PreviousTaskID))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return NotFound("找不到要继续的文本任务")
	}
	if err != nil {
		return err
	}
	var previous canvasGenerationInput
	reply := taskResultText(task.ResultJSON)
	if task.Type != "canvas_text" || task.Status != model.TaskStatusSucceeded || reply == "" ||
		json.Unmarshal([]byte(task.InputJSON), &previous) != nil || previous.SealedSkillID == "" || previous.Mode != "text" || metadataString(previous.Metadata, "source") != "cli" {
		return BadAuthRequest("只能继续已完成且有正文的封装技能文本任务")
	}
	if requested := strings.TrimSpace(req.Skill); requested != "" && requested != previous.SealedSkillID {
		return BadAuthRequest("续聊时不能切换技能")
	}
	req.Skill = previous.SealedSkillID
	req.conversationID = firstNonEmpty(metadataString(previous.Metadata, "conversationId"), task.ID)
	if strings.TrimSpace(req.Model) == "" {
		req.Model = metadataString(previous.Metadata, "openModelId")
		if req.Model == "" {
			return BadAuthRequest("原模型不可用，请指定续聊模型")
		}
	}
	for _, message := range previous.TextHistory {
		if message.Role == "user" || message.Role == "assistant" {
			req.History = append(req.History, OpenTextMessage{Role: message.Role, Content: message.Content})
		}
	}
	req.History = append(req.History, OpenTextMessage{Role: "user", Content: firstNonEmpty(previous.Prompt, task.Prompt)}, OpenTextMessage{Role: "assistant", Content: reply})
	return nil
}

// CreateOpenTextTask 建一条封装技能文本任务。输入结构与网页创作页文本模式对系统模型提交的一致
// （generation-task.ts 的 backendGenerationTaskInput）：渠道、协议、价格档由 CreateTask 按 channelId + 模型代码在服务端重建；
// 另加 sealedSkillId、metadata.source = "cli"；流式与否和网页默认一致，由后端按模型能力决定。
func (s *Service) CreateOpenTextTask(user *model.User, req OpenTextRequest, traceID, requestID string) (*OpenTextTaskCreated, error) {
	req.conversationID = newID()
	if strings.TrimSpace(req.PreviousTaskID) != "" {
		if err := s.continueOpenText(user.ID, &req); err != nil {
			return nil, err
		}
	}
	skillID := strings.TrimSpace(req.Skill)
	if skillID == "" {
		return nil, BadAuthRequest("必须指定技能")
	}
	selected, err := s.openTextModel(user, req.Model)
	if err != nil {
		return nil, err
	}
	history := make([]map[string]any, 0, len(req.History))
	for _, message := range req.History {
		history = append(history, map[string]any{"role": message.Role, "content": message.Content})
	}
	task, err := s.CreateTask(user.ID, CreateTaskRequest{
		Type:      "canvas_text",
		Operation: "text",
		Prompt:    req.Input,
		Model:     selected.channelID + "::" + selected.Code,
		Input: map[string]any{
			"mode":            "text",
			"prompt":          req.Input,
			"config":          map[string]any{"channelId": selected.channelID, "model": selected.Code},
			"textHistory":     history,
			"referenceImages": []any{},
			"referenceVideos": []any{},
			"referenceAudios": []any{},
			"sealedSkillId":   skillID,
			"metadata":        map[string]any{"source": "cli", "openModelId": selected.ID, "conversationId": req.conversationID},
		},
		TraceID:   traceID,
		RequestID: requestID,
	})
	if err != nil {
		return nil, err
	}
	return &OpenTextTaskCreated{TaskID: task.ID, Status: task.Status}, nil
}

// OpenTask 返回用户自己的任务结果：成功时只有正文，失败时是面向用户的错误提示；
// 实收积分是该任务名下已结算账单（模型费、技能费）的合计。
func (s *Service) OpenTask(userID, id string) (*OpenTaskView, error) {
	task, err := s.Task(userID, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, NotFound("任务不存在")
	}
	if err != nil {
		return nil, err
	}
	orders, err := s.repo.BillingOrdersForTask(userID, task.ID)
	if err != nil {
		return nil, err
	}
	view := &OpenTaskView{ID: task.ID, Status: task.Status, Error: task.Error}
	for _, order := range orders {
		if order.Status == model.BillingStatusSettled {
			view.ChargedMicrocredits += order.ActualAmountMicrocredits
		}
	}
	if task.Status == model.TaskStatusSucceeded {
		view.Text = taskResultText(task.ResultJSON)
	}
	return view, nil
}
