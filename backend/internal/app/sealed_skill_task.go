package app

// 封装技能文本任务：下单时固化技能版本并单开技能费账单，worker 在服务器上读取该版本正文注入系统提示词。
// 任务输入只存技能和版本 ID；技能正文不进任务输入、任务日志和结果。

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	"yingce/backend/internal/model"
	"yingce/backend/internal/repository"
)

const (
	sealedSkillInputKey        = "sealedSkillId"
	sealedSkillVersionInputKey = "sealedSkillVersionId"
)

// admitSealedSkillTask 只放行直接提交的平台托管模型文本任务，并把技能当前版本固化进任务输入。
func (s *Service) admitSealedSkillTask(userID string, req CreateTaskRequest, taskType string, input map[string]any, routed *RoutedModel) error {
	if req.admission != nil || input["agentRequests"] != nil {
		return BadAuthRequest("Agent 不能使用封装技能")
	}
	if req.creationPrepare != nil && !req.creationPrepare.sealedSkillAllowed {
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
	input[sealedSkillInputKey] = skill.ID
	input[sealedSkillVersionInputKey] = skill.CurrentVersionID
	return nil
}

// sealedSkillTaskBillingOrder 生成模型账单并挂上技能费账单。模型账单按含技能正文的输入估算 Token；
// 技能费按技能当前价格单开一笔固定价账单，模型名显示为「技能：名称」，和模型账单在同一事务冻结。
// 一个任务只收一次技能费：重试一个技能费已结算过的任务不再开技能费账单。
func (s *Service) sealedSkillTaskBillingOrder(userID string, task *model.Task, input map[string]any) (*model.BillingOrder, error) {
	skill, err := s.skillDomain().UsableSealedSkill(userID, stringValue(input[sealedSkillInputKey]))
	if err != nil {
		return nil, err
	}
	config, _ := input["config"].(map[string]any)
	conversation, err := json.Marshal([]any{input["prompt"], input["textHistory"]})
	if err != nil {
		return nil, err
	}
	budget := CloudAgentRequest{LogicalModelID: task.LogicalModelID, ChannelID: stringValue(config["channelId"]), ChannelModelKey: stringValue(config["channelModelKey"])}
	systemPrompt, err := s.sealedSkillSystemPrompt(skill.ID, stringValue(input[sealedSkillVersionInputKey]), budget, stringValue(config["systemPrompt"]), conversation)
	if err != nil {
		return nil, err
	}
	billingConfig := maps.Clone(config)
	billingConfig["systemPrompt"] = systemPrompt
	billingInput := maps.Clone(input)
	billingInput["config"] = billingConfig
	order, err := s.modelTaskBillingOrder(userID, task, billingInput)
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
	order.SealedSkillFeeOrder = &model.BillingOrder{
		ID: newID(), UserID: userID, IdempotencyKey: repository.SealedSkillFeeIdempotencyKey(order.ID),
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

// sealedSkillSystemPrompt 读取封装技能固化版本的 SKILL.md 及其引用的文本文件（读法同短剧写作技能），
// 拼在用户系统提示词前面。整包必须放进所选模型的输入预算，放不下就拒绝，不截断方法正文。
// budget 是任务固化的模型：逻辑模型按全部文本线路的交集取预算，系统渠道按渠道模型自身的文本能力取预算。
func (s *Service) sealedSkillSystemPrompt(skillID, versionID string, budget CloudAgentRequest, systemPrompt string, conversation []byte) (string, error) {
	reader, err := s.skillDomain().OpenSealedSkill(skillID, versionID)
	if err != nil {
		return "", err
	}
	available := make(map[string]bool, len(reader.Paths))
	for _, name := range reader.Paths {
		available[name] = true
	}
	queue := []string{"SKILL.md"}
	seen := make(map[string]bool)
	var content strings.Builder
	for len(queue) != 0 {
		filePath := queue[0]
		queue = queue[1:]
		if seen[filePath] {
			continue
		}
		seen[filePath] = true
		text, err := reader.ReadText(filePath)
		if err != nil {
			return "", err
		}
		if content.Len() != 0 {
			fmt.Fprintf(&content, "\n\n【同包方法文件 %s】\n", filePath)
		}
		content.WriteString(text)
		queue = append(queue, skillTextReferences(filePath, text, available, ".mdx", ".csv")...)
	}
	inputBudget := s.cloudAgentContextBudgetForRequest(budget).InputBudgetTokens
	room := inputBudget - cloudAgentEstimatedTokens([]byte(systemPrompt)) - cloudAgentEstimatedTokens(conversation)
	if cloudAgentEstimatedTokens([]byte(content.String())) > room {
		return "", BadAuthRequest(fmt.Sprintf("封装技能正文与本次输入超过所选模型的输入预算（%d tokens），请换用更大上下文的文本模型或缩短输入", inputBudget))
	}
	if strings.TrimSpace(systemPrompt) == "" {
		return content.String(), nil
	}
	return content.String() + "\n\n" + systemPrompt, nil
}

// applySealedSkill 在 worker 里把封装技能正文放进本次调用的系统提示词；只改内存里的调用输入，不回写任务。
func (s *Service) applySealedSkill(input *canvasGenerationInput, task model.Task) error {
	conversation, err := json.Marshal([]any{input.Prompt, input.TextHistory})
	if err != nil {
		return err
	}
	budget := CloudAgentRequest{LogicalModelID: task.LogicalModelID, ChannelID: input.Config.ChannelID, ChannelModelKey: input.Config.ChannelModelKey}
	input.Config.SystemPrompt, err = s.sealedSkillSystemPrompt(input.SealedSkillID, input.SealedSkillVersionID, budget, input.Config.SystemPrompt, conversation)
	return err
}
