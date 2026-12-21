package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
}
