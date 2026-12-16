package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestRunContinue(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Error("missing auth")
		}
		switch r.Method + " " + r.URL.Path {
		case "POST /api/open/v1/text":
			var req map[string]string
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req) != 2 || req["previousTaskId"] != "first" || req["input"] != "选第二个" {
				t.Errorf("unexpected continuation: %v %v", req, err)
			}
			fmt.Fprint(w, `{"code":0,"data":{"taskId":"second"}}`)
		case "GET /api/open/v1/tasks/second":
			fmt.Fprint(w, `{"code":0,"data":{"id":"second","status":"succeeded","text":"分镜结果","chargedMicrocredits":14}}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	if _, err := saveConfig(config{Site: server.URL, Key: "test-key"}); err != nil {
		t.Fatal(err)
	}
	stdout, stderr := os.Stdout, os.Stderr
	defer func() { os.Stdout, os.Stderr = stdout, stderr }()
	capture := func(name string) *os.File {
		f, err := os.CreateTemp(home, name)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		return f
	}
	os.Stdout, os.Stderr = capture("out"), capture("err")
	if err := runRun([]string{"--continue", "first", "选第二个"}); err != nil {
		t.Fatal(err)
	}
	out, err := os.ReadFile(os.Stdout.Name())
	if err != nil || string(out) != "分镜结果\n" {
		t.Fatalf("stdout: %q %v", out, err)
	}
	info, err := os.ReadFile(os.Stderr.Name())
	if err != nil || !strings.Contains(string(info), "任务 ID second") || !strings.Contains(string(info), "实收 0.000014 积分") {
		t.Fatalf("stderr: %q %v", info, err)
	}
}
