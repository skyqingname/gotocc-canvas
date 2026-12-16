// huabu 是画布的命令行工具：用画布里建的 API 密钥调用封装技能生成文本，
// 结果只输出纯文本，方便本地 Claude Code、Codex 等 Agent 直接读取。
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"unicode"
)

const usageText = `huabu：画布命令行工具，用画布 API 密钥调用封装技能生成文本。

用法：
  huabu login --site <站点地址> --key <API 密钥>
      保存站点和密钥到 ~/.huabu/config.json，并验证密钥。
  huabu models
      列出可用的文本模型。
  huabu skills
      列出可用的封装技能和每个会话首次成功使用的技能费。
  huabu run --skill <技能ID> --model <模型ID或代码> [--out 文件] [输入文本 | -]
      生成一条。输入取自参数；不写或写 - 时读标准输入。结果打印到标准输出，或写入 --out 文件。
  huabu run --continue <上一条任务ID> [--model <模型ID或代码>] [--out 文件] [回答 | -]
      沿用上次的技能和对话进度，只收本轮模型费。任务 ID 打印在标准错误中，可从已成功的任务继续。
  huabu batch --skill <技能ID> --model <模型ID或代码> --in <输入目录> --out <输出目录> [--concurrency N]
      批量生成。输入目录里每个 .txt/.md 文件是一条输入，结果写到输出目录同名 .md；
      已有结果的跳过，可断点续跑。有失败时退出码非 0。

选项写在输入文本之前。
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usageText)
		os.Exit(2)
	}
	commands := map[string]func([]string) error{
		"login":  runLogin,
		"models": runModels,
		"skills": runSkills,
		"run":    runRun,
		"batch":  runBatch,
	}
	command, found := commands[os.Args[1]]
	if !found {
		if os.Args[1] == "help" || os.Args[1] == "-h" || os.Args[1] == "--help" {
			fmt.Print(usageText)
			return
		}
		fmt.Fprintf(os.Stderr, "未知命令：%s\n\n%s", os.Args[1], usageText)
		os.Exit(2)
	}
	if err := command(os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "错误："+err.Error())
		os.Exit(1)
	}
}

func runLogin(args []string) error {
	fs := flag.NewFlagSet("login", flag.ExitOnError)
	site := fs.String("site", "", "画布站点地址，例如 https://canvas.example.com")
	key := fs.String("key", "", "在画布「设置 → API 密钥」里创建的密钥（hb- 开头）")
	fs.Parse(args)
	if *site == "" || *key == "" {
		return errors.New("login 需要 --site 和 --key")
	}
	cfg := config{Site: strings.TrimRight(strings.TrimSpace(*site), "/"), Key: strings.TrimSpace(*key)}
	var models []textModel
	if err := newClient(cfg).call(http.MethodGet, "/models", nil, &models); err != nil {
		return fmt.Errorf("验证密钥失败：%w", err)
	}
	path, err := saveConfig(cfg)
	if err != nil {
		return err
	}
	fmt.Printf("已登录 %s，可用文本模型 %d 个。配置已写入 %s\n", cfg.Site, len(models), path)
	return nil
}

func loggedInClient() (*client, error) {
	cfg, err := loadConfig()
	if err != nil {
		return nil, err
	}
	return newClient(cfg), nil
}

func runModels(args []string) error {
	flag.NewFlagSet("models", flag.ExitOnError).Parse(args)
	c, err := loggedInClient()
	if err != nil {
		return err
	}
	var models []textModel
	if err := c.call(http.MethodGet, "/models", nil, &models); err != nil {
		return err
	}
	rows := [][]string{{"ID", "代码", "名称", "价格"}}
	for _, item := range models {
		rows = append(rows, []string{item.ID, item.Code, item.Name, modelPrice(item)})
	}
	printTable(rows)
	return nil
}

func modelPrice(item textModel) string {
	switch item.BillingMode {
	case "token":
		return fmt.Sprintf("输入 %s / 输出 %s 积分每百万 Token", formatCredits(item.InputPriceMicrocredits), formatCredits(item.OutputPriceMicrocredits))
	case "per_second":
		return formatCredits(item.UnitPriceMicrocredits) + " 积分/秒"
	default:
		return formatCredits(item.UnitPriceMicrocredits) + " 积分/次"
	}
}

func runSkills(args []string) error {
	flag.NewFlagSet("skills", flag.ExitOnError).Parse(args)
	c, err := loggedInClient()
	if err != nil {
		return err
	}
	var skills []sealedSkill
	if err := c.call(http.MethodGet, "/skills", nil, &skills); err != nil {
		return err
	}
	rows := [][]string{{"ID", "名称", "技能费（积分/会话）", "作者", "简介"}}
	for _, item := range skills {
		rows = append(rows, []string{item.SkillID, item.SkillName, formatCredits(item.FeeMicrocredits), item.AuthorName, strings.Join(strings.Fields(item.Description), " ")})
	}
	printTable(rows)
	return nil
}

func runRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	skill := fs.String("skill", "", "技能 ID（huabu skills 查看）")
	model := fs.String("model", "", "模型 ID 或代码（huabu models 查看）")
	previous := fs.String("continue", "", "沿用上一条封装技能任务的对话")
	out := fs.String("out", "", "结果写入的文件；不填则打印到标准输出")
	fs.Parse(args)
	if strings.TrimSpace(*previous) == "" && (*skill == "" || *model == "") {
		return errors.New("run 需要 --skill 和 --model，或使用 --continue 续聊")
	}
	input := strings.Join(fs.Args(), " ")
	if input == "" || input == "-" {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return err
		}
		input = string(data)
	}
	c, err := loggedInClient()
	if err != nil {
		return err
	}
	request := textRequest{Model: *model, Skill: *skill, Input: normalizeInput(input), PreviousTaskID: strings.TrimSpace(*previous)}
	text, charged, err := c.generate(request, func(message string) { fmt.Fprintln(os.Stderr, message) }, func(id string) { fmt.Fprintln(os.Stderr, "任务 ID", id) })
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "实收 %s 积分\n", formatCredits(charged))
	if *out != "" {
		return os.WriteFile(*out, []byte(text), 0o644)
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	_, err = os.Stdout.WriteString(text)
	return err
}

// printTable 按显示宽度对齐（中日韩字符占两格）。
func printTable(rows [][]string) {
	widths := make([]int, len(rows[0]))
	for _, row := range rows {
		for index, cell := range row {
			widths[index] = max(widths[index], displayWidth(cell))
		}
	}
	for _, row := range rows {
		var line strings.Builder
		for index, cell := range row {
			line.WriteString(cell)
			if index < len(row)-1 {
				line.WriteString(strings.Repeat(" ", widths[index]-displayWidth(cell)+2))
			}
		}
		fmt.Println(line.String())
	}
}

func displayWidth(text string) int {
	width := 0
	for _, r := range text {
		if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) || (r >= 0x3000 && r <= 0x303F) || (r >= 0xFF00 && r <= 0xFF60) {
			width += 2
		} else {
			width++
		}
	}
	return width
}
