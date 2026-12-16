package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	// pollInterval 是查询任务状态的间隔。
	pollInterval = 2 * time.Second
	// queueRetryWait 是遇到「同时排队或运行的任务最多 N 个」时再次提交前的等待。
	queueRetryWait = 5 * time.Second
	// requestTimeout 是单个 HTTP 请求的超时；生成本身由轮询等待，不受它限制。
	requestTimeout = time.Minute
	// creditScale 与画布后端一致：1 积分 = 1,000,000 微积分。
	creditScale = 1_000_000
)

type config struct {
	Site string `json:"site"`
	Key  string `json:"key"`
}

func configPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".huabu", "config.json"), nil
}

func loadConfig() (config, error) {
	var cfg config
	path, err := configPath()
	if err != nil {
		return cfg, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, errors.New("尚未登录，请先运行：huabu login --site <站点地址> --key <API 密钥>")
	}
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("配置文件 %s 格式错误：%w", path, err)
	}
	return cfg, nil
}

func saveConfig(cfg config) (string, error) {
	path, err := configPath()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", err
	}
	return path, os.WriteFile(path, append(data, '\n'), 0o600)
}

type client struct {
	cfg  config
	http *http.Client
}

func newClient(cfg config) *client {
	return &client{cfg: cfg, http: &http.Client{Timeout: requestTimeout}}
}

// apiError 是开放接口返回的业务错误。
type apiError struct {
	Status     int
	Message    string
	RetryAfter time.Duration
}

func (e *apiError) Error() string { return e.Message }

// call 调用 /api/open/v1 下的接口，解开 {code, data, msg} 信封，把 data 解码进 out。
func (c *client) call(method, path string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, c.cfg.Site+"/api/open/v1"+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.Key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var envelope struct {
		Code int             `json:"code"`
		Data json.RawMessage `json:"data"`
		Msg  string          `json:"msg"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
		return fmt.Errorf("站点返回了无法识别的响应（HTTP %d），请检查站点地址", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK || envelope.Code != 0 {
		seconds, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
		return &apiError{Status: resp.StatusCode, Message: envelope.Msg, RetryAfter: time.Duration(seconds) * time.Second}
	}
	return json.Unmarshal(envelope.Data, out)
}

type textModel struct {
	ID                      string `json:"id"`
	Code                    string `json:"code"`
	Name                    string `json:"name"`
	BillingMode             string `json:"billingMode"`
	UnitPriceMicrocredits   int64  `json:"unitPriceMicrocredits"`
	InputPriceMicrocredits  int64  `json:"inputPriceMicrocredits"`
	OutputPriceMicrocredits int64  `json:"outputPriceMicrocredits"`
}

type sealedSkill struct {
	SkillID         string `json:"skillId"`
	SkillName       string `json:"skillName"`
	Description     string `json:"description"`
	FeeMicrocredits int64  `json:"feeMicrocredits"`
	AuthorName      string `json:"authorName"`
}

type taskView struct {
	ID                  string `json:"id"`
	Status              string `json:"status"`
	Text                string `json:"text"`
	Error               string `json:"error"`
	ChargedMicrocredits int64  `json:"chargedMicrocredits"`
}

// queueWait 判断提交失败是否是排队上限或频控，是则返回再次提交前要等的时间。
func queueWait(err error) (time.Duration, bool) {
	var apiErr *apiError
	if !errors.As(err, &apiErr) {
		return 0, false
	}
	if apiErr.Status == http.StatusTooManyRequests && apiErr.RetryAfter > 0 {
		return apiErr.RetryAfter, true
	}
	if apiErr.Status == http.StatusTooManyRequests || strings.Contains(apiErr.Message, "同时排队或运行的任务最多") {
		return queueRetryWait, true
	}
	return 0, false
}

type textRequest struct {
	Model          string `json:"model,omitempty"`
	Skill          string `json:"skill,omitempty"`
	Input          string `json:"input"`
	PreviousTaskID string `json:"previousTaskId,omitempty"`
}

// generate 提交一条封装技能文本任务并轮询到结束，返回正文和实收微积分。
// 排队已满时等待后重新提交，单条运行可在轮询前显示任务 ID。
func (c *client) generate(request textRequest, notice func(string), onCreated func(string)) (string, int64, error) {
	var created struct {
		TaskID string `json:"taskId"`
	}
	for {
		err := c.call(http.MethodPost, "/text", request, &created)
		wait, queued := queueWait(err)
		if !queued {
			if err != nil {
				return "", 0, err
			}
			break
		}
		notice(fmt.Sprintf("%s，%s 后重试", err.Error(), wait))
		time.Sleep(wait)
	}
	if onCreated != nil {
		onCreated(created.TaskID)
	}
	for {
		var task taskView
		if err := c.call(http.MethodGet, "/tasks/"+created.TaskID, nil, &task); err != nil {
			return "", 0, fmt.Errorf("查询任务 %s 失败：%w", created.TaskID, err)
		}
		switch task.Status {
		case "succeeded":
			return task.Text, task.ChargedMicrocredits, nil
		case "failed":
			return "", task.ChargedMicrocredits, fmt.Errorf("任务 %s 失败：%s", task.ID, task.Error)
		case "cancelled":
			return "", task.ChargedMicrocredits, fmt.Errorf("任务 %s 已取消", task.ID)
		}
		time.Sleep(pollInterval)
	}
}

// normalizeInput 去掉 Windows 记事本可能写入的 UTF-8 BOM，并把 CRLF 统一成 LF。
func normalizeInput(text string) string {
	text = strings.TrimPrefix(text, "\ufeff")
	return strings.ReplaceAll(text, "\r\n", "\n")
}

func formatCredits(microcredits int64) string {
	value := strconv.FormatFloat(float64(microcredits)/creditScale, 'f', 6, 64)
	value = strings.TrimRight(strings.TrimRight(value, "0"), ".")
	return value
}
