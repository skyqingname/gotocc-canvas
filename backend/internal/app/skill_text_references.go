package app

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

var skillTextLink = regexp.MustCompile("(?i)\\]\\(<?([^\\r\\n)]+)>?\\)|`([^`\\r\\n]+\\.(?:md|markdown|mdx|txt|csv))`")

func skillTextReferences(from, body string, files map[string]bool, extraExtensions ...string) []string {
	var result []string
	seen := map[string]bool{}
	visitSkillTextReferences(from, body, files, func(ref skillTextReference) {
		if !seen[ref.path] {
			seen[ref.path] = true
			result = append(result, ref.path)
		}
	}, extraExtensions...)
	return result
}

type skillTextReference struct {
	path, label, anchor string
}

// 同一文件可在多条路由中指向不同章节，按需读取需在去重前保留这些线索。
func visitSkillTextReferences(from, body string, files map[string]bool, visit func(skillTextReference), extraExtensions ...string) {
	for len(body) > 0 {
		match := skillTextLink.FindStringSubmatchIndex(body)
		if match == nil {
			break
		}
		start, end := match[2], match[3]
		inline := start < 0
		var label string
		if inline {
			start, end = match[4], match[5]
		} else if left := strings.LastIndexByte(body[:match[0]], '['); left >= 0 {
			label = body[left+1 : match[0]]
		}
		raw := strings.Trim(strings.TrimSpace(body[start:end]), "<>")
		body = body[match[1]:]
		if strings.Contains(raw, ":") || strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "\\") {
			continue
		}
		raw, anchor, _ := strings.Cut(raw, "#")
		raw, _, _ = strings.Cut(raw, "?")
		raw, _, _ = strings.Cut(raw, " \"")
		raw = strings.ReplaceAll(strings.Trim(raw, "<>"), "\\", "/")
		resolved := path.Join(path.Dir(from), raw)
		if resolved == ".." || strings.HasPrefix(resolved, "../") {
			continue
		}
		if inline && !files[resolved] {
			resolved = path.Clean(raw)
			if !files[resolved] {
				continue
			}
		}
		ext := strings.ToLower(path.Ext(raw))
		if ext != ".md" && ext != ".markdown" && ext != ".txt" && !slices.Contains(extraExtensions, ext) {
			continue
		}
		visit(skillTextReference{path: resolved, label: label, anchor: anchor})
	}
}
