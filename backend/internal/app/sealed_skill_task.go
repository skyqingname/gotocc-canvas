package app

// 下单时固化技能版本，同一会话共享一笔技能费。worker 只在上游请求中注入技能正文。

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"yingce/backend/internal/model"
	"yingce/backend/internal/repository"
)

const (
	sealedSkillInputKey        = "sealedSkillId"
	sealedSkillVersionInputKey = "sealedSkillVersionId"
	sealedSkillSessionInputKey = "sealedSkillSessionKey"
)

// admitSealedSkillTask 只放行直接提交的平台托管模型文本任务，并把技能当前版本固化进任务输入。
func (s *Service) admitSealedSkillTask(userID string, req CreateTaskRequest, taskType string, input map[string]any, routed *RoutedModel) error {
	if req.admission != nil || input["agentRequests"] != nil {
		return BadAuthRequest("Agent 不能使用封装技能")
	}
	if req.creationPrepare != nil && req.creationPrepare.sealedSkillMembershipID == "" {
		return BadAuthRequest("封装技能只能在文本节点直接使用")
	}
	// 平台托管模型是前台逻辑模型路由或系统渠道模型；自定义渠道和工作流的输入没有系统 channelId。
	if taskType != "canvas_text" || input["mode"] != "text" || isTextReplayTaskRequest(input) || (routed == nil && !taskInputUsesSystemChannel(input)) {
		return BadAuthRequest("封装技能只能用于平台托管模型的文本生成")
	}
	skillID, ok := input[sealedSkillInputKey].(string)
	if !ok {
		return BadAuthRequest("一次只能选择一个封装技能")
	}
	skill, err := s.skillDomain().UsableSealedSkill(userID, skillID)
	if err != nil {
		return err
	}
	// 声明式插件允许 system 消息，封装技能只接受用户和助手的历史问答。
	if history := input["textHistory"]; history != nil {
		raw, err := json.Marshal(history)
		var messages []providerTextMessage
		if err != nil || json.Unmarshal(raw, &messages) != nil {
			return BadAuthRequest("封装技能对话历史格式无效")
		}
		input["textHistory"] = validatedTextHistory(messages)
	}
	input[sealedSkillInputKey] = skill.ID
	input[sealedSkillVersionInputKey] = skill.CurrentVersionID
	metadata, _ := input["metadata"].(map[string]any)
	membershipID := ""
	if req.creationPrepare != nil {
		membershipID = req.creationPrepare.sealedSkillMembershipID
	}
	// 只信任服务端计算的会话键，客户端不能携带其他账号或工作空间的缴费凭证。
	input[sealedSkillSessionInputKey] = model.SealedSkillSessionKey(userID, membershipID, metadataString(metadata, "source"), metadataString(metadata, "conversationId"), skill.ID)
	return nil
}

// SealedSkillFeeQuote 为创作页显示本轮新增技能费，提交时在账户锁内重新确认。
func (s *Service) SealedSkillFeeQuote(userID, teamID, conversationID, skillID string) (map[string]any, error) {
	membershipID := ""
	if teamID != "" {
		member, err := s.requireTeamMember(userID, teamID, false)
		if err != nil {
			return nil, err
		}
		membershipID = member.ID
	}
	skill, err := s.skillDomain().UsableSealedSkill(userID, skillID)
	if err != nil {
		return nil, err
	}
	key := model.SealedSkillSessionKey(userID, membershipID, "create-page", conversationID, skill.ID)
	if key == "" {
		return nil, BadAuthRequest("缺少创作会话标识")
	}
	status, err := s.repo.SkillSessionFeeStatus(userID, key)
	if err != nil {
		return nil, err
	}
	fee := skill.FeeMicrocredits
	if status != "" {
		fee = 0
	}
	return map[string]any{"feeMicrocredits": fee, "status": string(status)}, nil
}

// sealedSkillTaskBillingOrder 生成模型账单并挂上技能费账单。模型账单按含技能正文的输入估算 Token；
// 技能费按技能当前价格单开一笔固定价账单，模型名显示为「技能：名称」，和模型账单在同一事务冻结。
// 同会话同技能只收一次；无会话标识的独立任务沿用按任务去重。
func (s *Service) sealedSkillTaskBillingOrder(userID string, task *model.Task, input map[string]any) (*model.BillingOrder, error) {
	skill, err := s.skillDomain().UsableSealedSkill(userID, stringValue(input[sealedSkillInputKey]))
	if err != nil {
		return nil, err
	}
	// 报价只读入口和清单，按最终回复可能带入的资料预留。导航由平台承担。
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	var draft canvasGenerationInput
	if err := json.Unmarshal(raw, &draft); err != nil {
		return nil, BadAuthRequest("封装技能文本任务输入格式无效")
	}
	if strings.TrimSpace(draft.Prompt) == "" {
		draft.Prompt = task.Prompt
	}
	if _, err := s.prepareCanvasGenerationPrompt(userID, &draft); err != nil {
		return nil, err
	}
	nav, err := s.openSealedNavigation(draft, *task)
	if err != nil {
		return nil, err
	}
	billingInput := maps.Clone(input)
	billingInput["prompt"] = draft.Prompt
	order, err := s.modelTaskBillingOrder(userID, task, billingInput, nav.reserveTokens)
	if err != nil {
		return nil, err
	}
	settled, err := s.repo.TaskHasSkillUsageRecord(task.ID)
	if err != nil {
		return nil, err
	}
	if settled {
		return order, nil
	}
	order.SkillSessionKey = stringValue(input[sealedSkillSessionInputKey])
	if order.SkillSessionKey != "" {
		status, err := s.repo.SkillSessionFeeStatus(userID, order.SkillSessionKey)
		if err != nil {
			return nil, err
		}
		if status != "" {
			return order, nil
		}
	}
	order.SealedSkillFeeOrder = &model.BillingOrder{
		SkillSessionKey: order.SkillSessionKey,
		ID:              newID(), UserID: userID, IdempotencyKey: repository.SealedSkillFeeIdempotencyKey(order.ID),
		Model: "技能：" + skill.Name, Capability: "text", Scene: "sealed_skill", BillingMode: "fixed_request",
		UnitPriceMicrocredits: skill.FeeMicrocredits, MultiplierBasisPoints: 10000, Quantity: 1,
		AmountMicrocredits: skill.FeeMicrocredits, ReservedAmountMicrocredits: skill.FeeMicrocredits, Status: model.BillingStatusReserved,
	}
	return order, nil
}

// billingOrderMaxCharge 是一次提交最多扣的积分：模型账单冻结额加技能费。
func billingOrderMaxCharge(order *model.BillingOrder) int64 {
	if order.SealedSkillFeeOrder == nil {
		return order.AmountMicrocredits
	}
	return order.AmountMicrocredits + order.SealedSkillFeeOrder.AmountMicrocredits
}

func (s *Service) openSealedNavigation(input canvasGenerationInput, task model.Task) (*sealedNavigation, error) {
	reader, err := s.skillDomain().OpenSealedSkill(input.SealedSkillID, input.SealedSkillVersionID)
	if err != nil {
		return nil, err
	}
	conversation, err := json.Marshal([]any{input.Prompt, input.TextHistory})
	if err != nil {
		return nil, err
	}
	budget := s.cloudAgentContextBudgetForRequest(CloudAgentRequest{
		LogicalModelID: task.LogicalModelID, ChannelID: input.Config.ChannelID,
		ChannelModelKey: firstNonEmpty(input.Config.ChannelModelKey, input.Config.Model),
	})
	room := budget.InputBudgetTokens - cloudAgentEstimatedTokens(conversation) - cloudAgentEstimatedTokens([]byte(input.Config.SystemPrompt+"\n\n"+sealedInteraction+sealedAsk))
	nav, err := newSealedNavigation(reader.Paths, reader.ReadText, room)
	if err != nil {
		return nil, err
	}
	nav.inputBudget = budget.InputBudgetTokens
	nav.reserveTokens = int64(cloudAgentEstimatedTokens([]byte(nav.content + sealedInteraction)))
	if len(nav.links) > 0 {
		// UTF-8 非 ASCII 至少占两个字节。按估算器每字 1.5 token 计算单文件上界。
		var sizes []int
		for path := range nav.available {
			size := min(sealedSkillReferenceTokens, int((reader.TextBytes(path)*3+3)/4))
			sizes = append(sizes, size+cloudAgentEstimatedTokens([]byte(sealedReferenceHeader(path))))
		}
		slices.Sort(sizes)
		extra := 0
		for _, size := range sizes[max(0, len(sizes)-sealedSkillMaxReferences):] {
			extra += size
		}
		nav.reserveTokens += int64(min(extra, nav.remaining) + cloudAgentEstimatedTokens([]byte(sealedAsk)))
	}
	return nav, nil
}
