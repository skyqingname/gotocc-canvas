package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type batchJob struct {
	name    string
	inPath  string
	outPath string
}

func runBatch(args []string) error {
	fs := flag.NewFlagSet("batch", flag.ExitOnError)
	skill := fs.String("skill", "", "技能 ID（huabu skills 查看）")
	model := fs.String("model", "", "模型 ID 或代码（huabu models 查看）")
	inDir := fs.String("in", "", "输入目录：每个 .txt/.md 文件是一条输入")
	outDir := fs.String("out", "", "输出目录：结果写到同名 .md")
	concurrency := fs.Int("concurrency", 3, "同时进行的条数")
	fs.Parse(args)
	if *skill == "" || *model == "" || *inDir == "" || *outDir == "" {
		return errors.New("batch 需要 --skill、--model、--in 和 --out")
	}
	if *concurrency < 1 {
		return errors.New("--concurrency 至少为 1")
	}
	c, err := loggedInClient()
	if err != nil {
		return err
	}
	jobs, err := batchJobs(*inDir, *outDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		return err
	}
	var pending []batchJob
	skipped := 0
	for _, job := range jobs {
		if _, err := os.Stat(job.outPath); err == nil {
			skipped++
			fmt.Printf("跳过 %s（已有结果）\n", job.name)
			continue
		}
		pending = append(pending, job)
	}

	var (
		mu        sync.Mutex
		done      int
		failed    int
		charged   int64
		waitGroup sync.WaitGroup
	)
	report := func(format string, values ...any) {
		mu.Lock()
		defer mu.Unlock()
		fmt.Printf(format+"\n", values...)
	}
	queue := make(chan batchJob)
	for range min(*concurrency, len(pending)) {
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			for job := range queue {
				report("开始 %s", job.name)
				amount, err := runBatchJob(c, *skill, *model, job, func(message string) { report("%s：%s", job.name, message) })
				mu.Lock()
				done++
				charged += amount
				if err != nil {
					failed++
					fmt.Printf("[%d/%d] 失败 %s：%s\n", done, len(pending), job.name, err)
				} else {
					fmt.Printf("[%d/%d] 完成 %s → %s（实收 %s 积分）\n", done, len(pending), job.name, job.outPath, formatCredits(amount))
				}
				mu.Unlock()
			}
		}()
	}
	for _, job := range pending {
		queue <- job
	}
	close(queue)
	waitGroup.Wait()

	fmt.Printf("共 %d 条：成功 %d，失败 %d，跳过 %d；实收合计 %s 积分\n", len(jobs), len(pending)-failed, failed, skipped, formatCredits(charged))
	if failed > 0 {
		return fmt.Errorf("%d 条失败，重新运行同一命令只会补跑失败和未完成的条目", failed)
	}
	return nil
}

// batchJobs 列出输入目录里的 .txt/.md 文件（不进子目录），按文件名排序。
func batchJobs(inDir, outDir string) ([]batchJob, error) {
	entries, err := os.ReadDir(inDir)
	if err != nil {
		return nil, err
	}
	var jobs []batchJob
	sources := map[string]string{}
	for _, entry := range entries {
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if entry.IsDir() || (ext != ".txt" && ext != ".md") {
			continue
		}
		outName := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name())) + ".md"
		if previous, exists := sources[outName]; exists {
			return nil, fmt.Errorf("%s 和 %s 的结果都会写到 %s，请改名后再运行", previous, entry.Name(), outName)
		}
		sources[outName] = entry.Name()
		jobs = append(jobs, batchJob{name: entry.Name(), inPath: filepath.Join(inDir, entry.Name()), outPath: filepath.Join(outDir, outName)})
	}
	if len(jobs) == 0 {
		return nil, fmt.Errorf("输入目录 %s 里没有 .txt 或 .md 文件", inDir)
	}
	return jobs, nil
}

// runBatchJob 生成一条并写出结果。先写临时文件再改名，中断时不会留下被当成已完成的半截结果。
func runBatchJob(c *client, skill, model string, job batchJob, notice func(string)) (int64, error) {
	data, err := os.ReadFile(job.inPath)
	if err != nil {
		return 0, err
	}
	text, charged, err := c.generate(textRequest{Skill: skill, Model: model, Input: normalizeInput(string(data))}, notice, nil)
	if err != nil {
		return charged, err
	}
	temporary := job.outPath + ".tmp"
	if err := os.WriteFile(temporary, []byte(text), 0o644); err != nil {
		return charged, err
	}
	return charged, os.Rename(temporary, job.outPath)
}
