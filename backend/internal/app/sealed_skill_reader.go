package app

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"unicode"
)

const (
	// 大窗口也限制参考资料的数量和长度。入口始终完整保留，只有补充资料参与选章。
	sealedSkillMaxReferences   = 4
	sealedSkillContextTokens   = 32_768
	sealedSkillReferenceTokens = 8_192
	sealedSkillCurrentWeight   = 4
)

type sealedSkillQuery struct {
	current, previous []string
}

func newSealedSkillQuery(prompt string, history []providerTextMessage) sealedSkillQuery {
	// 长剧本的实际要求常在末尾。复用技能搜索的中文双字切分，检索词数量有上限。
	words := func(text string) []string {
		runes := []rune(strings.TrimSpace(text))
		if len(runes) <= 64 {
			return cloudAgentSkillSearchTokens(text)
		}
		head := cloudAgentSkillSearchTokens(string(runes[:64]))
		tail := cloudAgentSkillSearchTokens(string(runes[len(runes)-64:]))
		for _, term := range tail {
			if !slices.Contains(head, term) {
				head = append(head, term)
			}
		}
		return head
	}
	q := sealedSkillQuery{current: words(prompt)}
	for i := len(history) - 1; i >= 0; i-- {
		if strings.EqualFold(strings.TrimSpace(history[i].Role), "user") && strings.TrimSpace(history[i].Content) != "" {
			q.previous = words(history[i].Content)
			break
		}
	}
	return q
}

func (q sealedSkillQuery) score(text string) int {
	text = strings.ToLower(text)
	hits := func(words []string) int {
		count := 0
		for _, word := range words {
			if strings.Contains(text, word) {
				count++
			}
		}
		return count
	}
	// 追问可沿用上一轮主题，明确换题时优先本轮。
	return sealedSkillCurrentWeight*hits(q.current) + hits(q.previous)
}

func sealedSkillHeadingKey(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, text)
}

// 大文件按 Markdown 标题分章，优先链接指定的锚点和命中任务的章节，按原序拼回。
// 整章放不下时只在空行处分段，保留代码块，避免把半条规则作为完整指令。
func (q sealedSkillQuery) selectSections(text string, anchors []string, budget int) string {
	if cloudAgentEstimatedTokens([]byte(text)) <= budget {
		return text
	}
	type section struct{ start, end, score, tokens int }
	var sections []section
	var fence, heading string
	keys := make(map[string]bool)
	for _, anchor := range anchors {
		if key := sealedSkillHeadingKey(anchor); key != "" {
			keys[key] = true
		}
	}
	start, offset := 0, 0
	add := func(start, end int) {
		if start == end {
			return
		}
		body := text[start:end]
		tokens := cloudAgentEstimatedTokens([]byte(body))
		if tokens > budget || strings.TrimSpace(body) == "" {
			return
		}
		score := 3*q.score(heading) + q.score(body)
		if len(keys) > 0 && keys[sealedSkillHeadingKey(heading)] {
			score = math.MaxInt
		}
		if score > 0 || start == 0 {
			sections = append(sections, section{start, end, score, tokens})
		}
	}
	addChapter := func(end int) {
		if cloudAgentEstimatedTokens([]byte(text[start:end])) <= budget {
			add(start, end)
			return
		}
		var code string
		first, pos := start, start
		for line := range strings.SplitAfterSeq(text[start:end], "\n") {
			dramaSkillMarkdownHeading(line, &code)
			pos += len(line)
			if code == "" && strings.TrimSpace(line) == "" {
				add(first, pos)
				first = pos
			}
		}
		add(first, end)
	}
	for line := range strings.SplitAfterSeq(text, "\n") {
		if title := dramaSkillMarkdownHeading(line, &fence); title != "" {
			addChapter(offset)
			start, heading = offset, title
		}
		offset += len(line)
	}
	addChapter(offset)
	slices.SortStableFunc(sections, func(a, b section) int {
		return cmp.Compare(b.score, a.score)
	})
	var selected []section
	for _, part := range sections {
		if part.tokens <= budget {
			selected = append(selected, part)
			budget -= part.tokens
		}
	}
	slices.SortFunc(selected, func(a, b section) int { return cmp.Compare(a.start, b.start) })
	var result strings.Builder
	for _, part := range selected {
		result.WriteString(text[part.start:part.end])
	}
	return result.String()
}
