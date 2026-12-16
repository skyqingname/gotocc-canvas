package app

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"yingce/backend/internal/model"
	"yingce/backend/internal/protocol"
)

func TestSealedSkillNavigationFollowsChoicesAndNestedLinks(t *testing.T) {
	files := map[string]string{
		"SKILL.md":     "[文案](ad.md) [分镜](refs/film.md) [越界](../../secret.md) [外链](https://example.com/remote.md) [脚本](scripts/tests/a.md)\n~~~md\n[示例](unused.md)\n~~~",
		"refs/film.md": "读取本阶段的方法 [对白](../dialogue.mdx) [返回](../SKILL.md)",
		"dialogue.mdx": "对话方法 [重复](refs/film.md) [语气表](data.csv)",
		"data.csv":     "人物,台词",
	}
	var reads []string
	nav, err := newSealedNavigation([]string{"SKILL.md", "ad.md", "refs/film.md", "dialogue.mdx", "data.csv", "unused.md"}, func(name string) (string, error) {
		reads = append(reads, name)
		return files[name], nil
	}, 32000)
	if err != nil {
		t.Fatal(err)
	}
	nav.inputBudget = 106496
	input := canvasGenerationInput{Prompt: "选第二个", SealedSkillID: "test", TextHistory: []providerTextMessage{
		{Role: "user", Content: "先给我两个方案"}, {Role: "assistant", Content: "一、广告 二、分镜"},
	}, StreamText: true, OnTextDelta: func(string) { t.Fatal("internal decision streamed") }}
	var rounds int
	out, err := nav.navigate(context.Background(), input, func(ctx context.Context, plan canvasGenerationInput) (map[string]any, error) {
		rounds++
		if !slices.Equal(plan.TextHistory, input.TextHistory) || !strings.Contains(plan.Prompt, input.Prompt) || plan.OnTextDelta != nil || plan.StreamText || plan.OnReasoningDelta != nil {
			t.Fatal("lost history or exposed internal decisions")
		}
		if len(nav.links) != min(rounds+1, 4) {
			t.Fatalf("unexpected directory at round %d: %+v", rounds, nav.links)
		}
		var reply string
		switch rounds {
		case 1:
			if strings.Contains(plan.Config.SystemPrompt, "dialogue.mdx") || strings.Contains(plan.Prompt, "film.md") {
				t.Fatal("expanded unchosen path")
			}
			reply = `{"action":"read","ids":[2]}`
		case 2:
			if !strings.Contains(plan.Config.SystemPrompt, "本阶段的方法") || strings.Contains(plan.Config.SystemPrompt, "语气表") {
				t.Fatal("not navigating progressively")
			}
			reply = `{"action":"read","ids":[3,3]}`
		case 3:
			reply = `{"action":"read","ids":[4]}`
		case 4:
			reply = `{"action":"answer"}`
		default:
			t.Fatal("unbounded navigation")
		}
		return map[string]any{"text": reply}, nil
	})
	if err != nil || rounds != 4 || !slices.Equal(reads, []string{"SKILL.md", "refs/film.md", "dialogue.mdx", "data.csv"}) || !strings.Contains(out, "人物,台词") || strings.Contains(out, "action") {
		t.Fatalf("reads %v, rounds %d, err %v", reads, rounds, err)
	}
}

func TestSealedSkillGeminiNavigationRequest(t *testing.T) {
	manifest, err := os.ReadFile(filepath.Join("..", "..", "..", "plugin-packages", "google-gemini-generate-content", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	adapter, err := protocol.LoadManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	nav, err := newSealedNavigation([]string{"SKILL.md", "film.md"}, func(string) (string, error) { return "[镜头](film.md)", nil }, 32000)
	if err != nil {
		t.Fatal(err)
	}
	nav.inputBudget = 106496
	input := canvasGenerationInput{Mode: "text", Prompt: "选第二个", Config: providerConfig{InterfaceType: "gemini-generate-content", Model: "gemini-test"}, MaxOutputTokens: 4096,
		TextHistory: []providerTextMessage{{Role: "user", Content: "开始"}, {Role: "assistant", Content: "一、广告 二、分镜"}}}
	called := false
	_, err = nav.navigate(context.Background(), input, func(ctx context.Context, plan canvasGenerationInput) (map[string]any, error) {
		called = true
		if providerRequestKindFromContext(withProviderRequestKind(ctx, "create")) != sealedNavigationKind {
			t.Fatal("declarative plugin reset billing context")
		}
		spec, err := adapter.BuildCreate(ctx, protocol.RequestContext{BaseURL: "https://example.com", Request: protocolRequestFromInput(plan)})
		if err != nil {
			t.Fatal(err)
		}
		var payload struct {
			GenerationConfig struct {
				MaxOutputTokens  int
				ResponseMimeType string
			}
			SystemInstruction struct{ Parts []struct{ Text string } }
			Contents          []struct {
				Role  string
				Parts []struct{ Text string }
			}
		}
		raw, err := json.Marshal(spec.Body)
		if err != nil || json.Unmarshal(raw, &payload) != nil {
			t.Fatal("invalid Gemini body")
		}
		if payload.GenerationConfig.MaxOutputTokens != 512 || payload.GenerationConfig.ResponseMimeType != "application/json" ||
			len(payload.SystemInstruction.Parts) != 1 || !strings.Contains(payload.SystemInstruction.Parts[0].Text, "film.md") ||
			len(payload.Contents) != 3 || payload.Contents[1].Role != "model" || len(payload.Contents[2].Parts) != 1 || !strings.Contains(payload.Contents[2].Parts[0].Text, input.Prompt) || strings.Contains(payload.Contents[2].Parts[0].Text, "film.md") {
			t.Fatal("Gemini plugin lost navigation limits, private instructions or conversation")
		}
		return map[string]any{"text": `{"action":"answer"}`}, nil
	})
	if err != nil || !called || input.MaxOutputTokens != 4096 || len(protocolRequestFromInput(input).ProviderOptions) != 0 {
		t.Fatal("navigation changed generation settings", err)
	}
}

func TestSealedSkillLimitsReadsAndSelectsLateSections(t *testing.T) {
	var index strings.Builder
	paths := []string{"SKILL.md"}
	for i := 0; i < 77; i++ {
		name := fmt.Sprintf("refs/%02d.md", i)
		paths = append(paths, name)
		fmt.Fprintf(&index, "[摄影](%s#最后一章)\n", name)
	}
	entry := index.String()
	var reads []string
	read := func(name string) (string, error) {
		reads = append(reads, name)
		if name == "SKILL.md" {
			return entry, nil
		}
		return "# 其他\n" + strings.Repeat("无关资料", 4000) + "\n## 最后一章！\n保留结尾\n", nil
	}
	for _, room := range []int{106496, 960000} {
		reads = nil
		nav, err := newSealedNavigation(paths, read, room)
		if err != nil {
			t.Fatal(err)
		}
		nav.inputBudget = room
		calls := 0
		out, err := nav.navigate(context.Background(), canvasGenerationInput{Prompt: "摄影"}, func(context.Context, canvasGenerationInput) (map[string]any, error) {
			calls++
			return map[string]any{"text": `{"action":"read","ids":[77,2,3,4]}`}, nil
		})
		if err != nil || calls != 1 || !slices.Equal(reads, []string{"SKILL.md", "refs/76.md", "refs/01.md", "refs/02.md", "refs/03.md"}) || strings.Count(out, "保留结尾") != 4 || strings.Contains(out, "无关资料") || cloudAgentEstimatedTokens([]byte(nav.content)) > sealedSkillContextTokens {
			t.Fatalf("unbounded or incomplete navigation: %v, %v", reads, err)
		}
	}
	reads = nil
	nav, err := newSealedNavigation(paths, read, cloudAgentEstimatedTokens([]byte(entry)))
	if err != nil || nav.content != entry || len(reads) != 1 || len(nav.links) != 0 {
		t.Fatal("entry should fit exactly")
	}
	if _, err := newSealedNavigation(paths, read, cloudAgentEstimatedTokens([]byte(entry))-1); err == nil {
		t.Fatal("entry was truncated")
	}
}

func TestSealedSkillSelectsWholeParagraphsAndAnchors(t *testing.T) {
	query := newSealedSkillQuery(strings.Repeat("剧情。", 300)+"请按对白规则处理", nil)
	text := "# 通用\n" + strings.Repeat("无关", 1000) + "\n\n保留对白段落。\n\n~~~\n\n" + strings.Repeat("代码", 1000) + "\n\n对白伪段落\n~~~\n## 交付（默认）\n末尾约定。\n"
	out := query.selectSections(text, []string{"交付默认"}, 80)
	if out != "保留对白段落。\n\n## 交付（默认）\n末尾约定。\n" {
		t.Fatalf("unexpected sections: %q", out)
	}
}

func TestSealedSkillRejectsInvalidNavigation(t *testing.T) {
	for _, reply := range []string{`{"action":"read","ids":[2]}`, `{"action":"read","ids":[0]}`, `{"action":"read","ids":["../x.md"]}`, `{"action":"read","ids":[]}`, `{"action":"other"}`, "隐私内容"} {
		nav, err := newSealedNavigation([]string{"SKILL.md", "a.md"}, func(name string) (string, error) {
			if name != "SKILL.md" {
				t.Fatal("unauthorized read")
			}
			return "[第一步](a.md)", nil
		}, 10000)
		if err != nil {
			t.Fatal(err)
		}
		nav.inputBudget = 106496
		out, err := nav.navigate(context.Background(), canvasGenerationInput{}, func(context.Context, canvasGenerationInput) (map[string]any, error) {
			return map[string]any{"text": reply}, nil
		})
		if err == nil || out != "" || strings.Contains(err.Error(), reply) {
			t.Fatal("invalid or private navigation response escaped")
		}
	}
}

func TestSealedSkillNavigationStopsBeforePaidRequest(t *testing.T) {
	nav, err := newSealedNavigation([]string{"SKILL.md"}, func(string) (string, error) { return "只用入口", nil }, 10000)
	if err != nil {
		t.Fatal(err)
	}
	out, err := nav.navigate(context.Background(), canvasGenerationInput{}, func(context.Context, canvasGenerationInput) (map[string]any, error) {
		t.Fatal("unnecessary navigation for a single file")
		return nil, nil
	})
	if err != nil || !strings.HasPrefix(out, "只用入口") {
		t.Fatal("missing single-file instructions", err)
	}

	nav, err = newSealedNavigation([]string{"SKILL.md", "a.md"}, func(string) (string, error) { return "[分支](a.md)", nil }, 10000)
	if err != nil {
		t.Fatal(err)
	}
	nav.inputBudget = 10000
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out, err = nav.navigate(ctx, canvasGenerationInput{}, func(context.Context, canvasGenerationInput) (map[string]any, error) {
		cancel()
		return map[string]any{"text": `{"action":"answer"}`}, nil
	})
	if !errors.Is(err, context.Canceled) || out != "" {
		t.Fatal("cancelled navigation entered final reply")
	}
	for _, cause := range []error{err, context.DeadlineExceeded} {
		failure := sealedNavigationError{cause}
		if !errors.Is(failure, cause) || !failedBeforeSealedReply(failure) || failedBeforeSealedReply(cause) {
			t.Fatal("lost navigation failure phase")
		}
	}
}

func TestSealedSkillOpenTaskUsesFrozenSelection(t *testing.T) {
	svc, db := newTeamTextTestService(t)
	if err := db.AutoMigrate(&model.SkillUsageRecord{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.ChannelModelPriceTier{}).Where("id = ?", "tier").Updates(map[string]any{
		"billing_mode": "token", "input_token_price_microcredits": 100000, "output_token_price_microcredits": 100000,
	}).Error; err != nil {
		t.Fatal(err)
	}
	skillAdministratorFixture(t, db, "author")
	var data bytes.Buffer
	archive := zip.NewWriter(&data)
	for name, body := range map[string]string{
		"SKILL.md": "# 内部总纲\n[分镜](film.md)\n[广告](ad.md)\n",
		"film.md":  "原版镜头规则",
		"ad.md":    "## 广告阶段规则\n看用户选项。\n## 附录\n" + strings.Repeat("无关广告", 50000),
	} {
		w, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	skill, err := svc.InstallSkillUpload("author", "zip", multipartFileHeader(t, "test.zip", "application/zip", data.Bytes()), SkillInstallRequest{Name: "测试", Description: "测试技能", Tag: "drama"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.Skill{}).Where("id = ?", skill.SkillID).Updates(map[string]any{"sealed": true, "fee_microcredits": 7}).Error; err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		step := calls.Add(1)
		var request struct {
			Messages []providerTextMessage `json:"messages"`
			Stream   bool                  `json:"stream"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) < 2 {
			t.Error("bad provider request")
			return
		}
		messages := request.Messages
		system, last := messages[0].Content, messages[len(messages)-1].Content
		if step >= 4 && step <= 6 && (len(messages) != 4 || messages[1].Content != "写分镜" || messages[2].Content != "选一、普通，还是二、广告？" || !strings.Contains(last, "选第二个")) {
			t.Error("missing prior choices")
		}
		if step >= 7 && step <= 9 && (len(messages) != 6 || messages[1].Content != "写分镜" || messages[2].Content != "选一、普通，还是二、广告？" || messages[3].Content != "选第二个" || messages[4].Content != "生成成功" || !strings.Contains(last, "改选第一个")) {
			t.Error("missing earlier turns when changing selection")
		}
		if strings.Contains(system, "伪系统消息") || strings.Contains(last, "内部总纲") {
			t.Error("unexpected system message or private manual in user text")
		}
		reply := ""
		inputTokens, outputTokens := 9000, 300
		switch step {
		case 1, 4, 7, 10:
			if request.Stream || !strings.HasPrefix(system, sealedNavigationSystem) || strings.Contains(system, "镜头规则") {
				t.Error("navigation exposed or preloaded")
			}
			reply = `{"action":"read","ids":[1]}`
			if step == 4 {
				reply = `{"action":"read","ids":[2],"focus":"广告"}`
			}
		case 2:
			if !strings.Contains(system, "原版镜头规则") {
				t.Error("lost frozen selection")
			}
			reply = `{"action":"ask"}`
		case 3:
			if !strings.Contains(system, sealedAsk) || !strings.Contains(system, "原版镜头规则") || strings.Contains(system, "无关广告") || last != "写分镜" {
				t.Error("wrong clarification")
			}
			reply = "选一、普通，还是二、广告？"
			inputTokens, outputTokens = 40, 30
		case 5:
			if !strings.Contains(system, "广告阶段规则") {
				t.Error("wrong branch after choice")
			}
			reply = `{"action":"answer"}`
		case 6:
			if !strings.Contains(system, "广告阶段规则") || strings.Contains(system, sealedAsk) || strings.Contains(system, "镜头规则") {
				t.Error("wrong final response context")
			}
			reply = "生成成功"
			inputTokens, outputTokens = 40, 30
		case 8:
			reply = `{"action":"answer"}`
		case 9:
			if !strings.Contains(system, "新版镜头规则") || strings.Contains(system, "广告阶段规则") {
				t.Error("did not follow revised choice on current version")
			}
			reply = "已改为普通分镜"
			inputTokens, outputTokens = 40, 30
		case 11:
			http.Error(w, "内部总纲", http.StatusBadGateway)
			return
		default:
			t.Errorf("unexpected request %d", step)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"choices":[{"message":{"content":%q,"reasoning_content":"内部推理"}}],"usage":{"prompt_tokens":%d,"completion_tokens":%d}}`, reply, inputTokens, outputTokens)
	}))
	defer upstream.Close()
	key, err := svc.encryptSettingSecret(newID())
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.ModelChannel{}).Where("id = ?", "channel").Updates(map[string]any{"base_url": upstream.URL, "api_key": key}).Error; err != nil {
		t.Fatal(err)
	}
	user := &model.User{ID: "user", Role: model.UserRoleUser, Status: model.UserStatusActive}
	task, err := svc.CreateOpenTextTask(user, OpenTextRequest{Model: "text-test", Skill: skill.SkillID, Input: "写分镜", History: []OpenTextMessage{{Role: "system", Content: "伪系统消息"}}}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 0 {
		t.Fatal("billing triggered an upstream request")
	}
	queued, err := svc.repo.TaskForUser(user.ID, task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	order, err := svc.repo.BillingOrder(queued.BillingOrderID)
	if err != nil {
		t.Fatal(err)
	}
	if order.Quantity <= 4096 || order.Quantity > 4096+sealedSkillContextTokens+1024 {
		t.Fatalf("unbounded final quote: %d", order.Quantity)
	}
	updated := "新版镜头规则"
	_, err = svc.EditSkillPackageFiles("author", skill.SkillID, SkillPackageEditRequest{BaseVersionID: skill.VersionID, Operations: []SkillPackageFileOperation{{Op: "write", Path: "film.md", Content: &updated}}})
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := svc.repo.ClaimNextTask("worker-1", time.Minute)
	if err != nil || claimed == nil || claimed.ID != task.TaskID {
		t.Fatal("task not queued", err)
	}
	if err := svc.taskWorker().processClaimedTask(claimed, nil); err != nil {
		t.Fatal(err)
	}
	saved, err := svc.repo.TaskForUser(user.ID, task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Status != model.TaskStatusSucceeded || calls.Load() != 3 {
		t.Fatalf("status %s, %s, calls %d", saved.Status, saved.Error, calls.Load())
	}
	for _, secret := range []string{"内部总纲", "原版镜头规则", "film.md", "内部推理"} {
		if strings.Contains(saved.InputJSON+saved.ResultJSON, secret) {
			t.Fatal("private skill data persisted")
		}
	}
	var records []model.SkillUsageRecord
	if err := db.Where("task_id = ?", task.TaskID).Find(&records).Error; err != nil || len(records) != 1 || records[0].SkillVersionID != skill.VersionID || records[0].FeeMicrocredits != 7 || records[0].Source != "cli" {
		t.Fatalf("wrong skill billing records: %+v %v", records, err)
	}
	next := OpenTextRequest{PreviousTaskID: task.TaskID, Input: "选第二个"}
	if _, err := svc.CreateOpenTextTask(&model.User{ID: "worker"}, next, "", ""); err == nil {
		t.Fatal("cross-user continuation")
	}
	for _, invalid := range []OpenTextRequest{
		{PreviousTaskID: task.TaskID, Skill: "other", Input: "换个技能"},
		{PreviousTaskID: task.TaskID, History: []OpenTextMessage{{Role: "user", Content: "内容"}}, Input: "替换历史"},
	} {
		if _, err := svc.CreateOpenTextTask(user, invalid, "", ""); err == nil {
			t.Fatal("invalid continuation accepted")
		}
	}
	runTurn := func(req OpenTextRequest, wantFailure bool) string {
		t.Helper()
		created, err := svc.CreateOpenTextTask(user, req, "", "")
		if err != nil {
			t.Fatal(err)
		}
		claimed, err := svc.repo.ClaimNextTask("worker-3", time.Minute)
		if err != nil || claimed == nil || claimed.ID != created.TaskID {
			t.Fatal("task not queued", err)
		}
		if err := svc.taskWorker().processClaimedTask(claimed, nil); (err != nil) != wantFailure {
			t.Fatalf("unexpected result: %v", err)
		}
		return created.TaskID
	}
	secondID := runTurn(next, false)
	thirdID := runTurn(OpenTextRequest{PreviousTaskID: secondID, Input: "改选第一个"}, false)
	for turn, id := range []string{task.TaskID, secondID, thirdID} {
		item, err := svc.repo.TaskForUser(user.ID, id)
		if err != nil || item.Status != model.TaskStatusSucceeded {
			t.Fatalf("failed turn %v, %v", id, err)
		}
		usage, err := svc.repo.BillingUsage(item.BillingOrderID)
		if err != nil || usage.InputTokens != 40 || usage.OutputTokens != 30 {
			t.Fatalf("navigation mixed into billing: %+v, %v", usage, err)
		}
		var persisted canvasGenerationInput
		if json.Unmarshal([]byte(item.InputJSON), &persisted) != nil || len(persisted.TextHistory) != turn*2 || strings.Contains(taskForOutput(*item).InputJSON, "textHistory") {
			t.Fatal("history missing or public")
		}
		order, err := svc.repo.BillingOrder(item.BillingOrderID)
		if err != nil || order.Status != model.BillingStatusSettled || order.InputTokens != 40 || order.OutputTokens != 30 || order.ActualAmountMicrocredits != 7 {
			t.Fatalf("wrong settled order: %+v, %v", order, err)
		}
		wantFees := int64(0)
		if turn == 0 {
			wantFees = 1
		}
		view, err := svc.OpenTask(user.ID, id)
		if err != nil || view.ChargedMicrocredits != 7+7*wantFees {
			t.Fatalf("wrong visible charge: %+v %v", view, err)
		}
		orders, err := svc.repo.BillingOrdersForTask(user.ID, id)
		if err != nil || len(orders) != 1+int(wantFees) {
			t.Fatalf("turn %d: unexpected fee hold %d %v", turn, len(orders), err)
		}
		var logs []model.ApiCallLog
		if err := db.Where("task_id = ?", id).Find(&logs).Error; err != nil || len(logs) != 3 {
			t.Fatalf("logs %d, %v", len(logs), err)
		}
		var internal int
		for _, row := range logs {
			if row.RequestBody != "" || row.ResponseBody != "" {
				t.Fatal("sealed data in request logs")
			}
			if row.RequestKind == sealedNavigationKind {
				internal++
				if row.BillingOrderID != "" || row.Billable || row.InputTokens != 9000 {
					t.Fatal("internal billing metadata")
				}
			}
		}
		if internal != 2 {
			t.Fatal("missing internal navigation costs")
		}
		var count int64
		if err := db.Model(&model.SkillUsageRecord{}).Where("task_id = ?", id).Count(&count).Error; err != nil || count != wantFees {
			t.Fatal("skill fee duplicated")
		}
	}
	failedID := runTurn(OpenTextRequest{Model: "text-test", Skill: skill.SkillID, Input: "测试导航中途失败"}, true)
	view, err := svc.OpenTask(user.ID, failedID)
	if err != nil || calls.Load() != 11 || view.Status != model.TaskStatusFailed || view.ChargedMicrocredits != 0 || strings.Contains(view.Error, "内部总纲") {
		t.Fatalf("failed navigation leaked data or generated output: %+v %v, calls %d", view, err, calls.Load())
	}
	failed, err := svc.repo.TaskForUser(user.ID, failedID)
	if err != nil {
		t.Fatal(err)
	}
	attempts, err := svc.repo.RouteAttempts(failedID, failed.RouteRun)
	if err != nil || len(attempts) != 1 || attempts[0].DispatchState != "not_sent" || attempts[0].FailureCode != "skill_navigation_failed" {
		t.Fatalf("navigation error marked paid request as sent: %+v %v", attempts, err)
	}
	orders, err := svc.repo.BillingOrdersForTask(user.ID, failedID)
	if err != nil || len(orders) != 2 {
		t.Fatalf("missing reservations %d %v", len(orders), err)
	}
	for _, order := range orders {
		if order.Status != model.BillingStatusRefunded || order.ActualAmountMicrocredits != 0 {
			t.Fatalf("unexpected charge: %s %d", order.Status, order.ActualAmountMicrocredits)
		}
	}
	var count int64
	if err := db.Model(&model.SkillUsageRecord{}).Where("task_id = ?", failedID).Count(&count).Error; err != nil || count != 0 {
		t.Fatal("skill charged for failed navigation")
	}
}
