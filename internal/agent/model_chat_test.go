package agent

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestNativeToolCallsAndPlainReply(t *testing.T) {
	e := engine(t)
	p := fixture(t)
	var mu sync.Mutex
	requests := []string{}
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		requests = append(requests, string(body))
		n := len(requests)
		mu.Unlock()

		if n == 1 {
			json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{
				"role":    "assistant",
				"content": "",
				"tool_calls": []any{map[string]any{
					"id":   "call_read_1",
					"type": "function",
					"function": map[string]string{
						"name":      "read",
						"arguments": `{"path":"answer"}`,
					},
				}},
			}}}})
			return
		}
		// 第二轮不再调用工具，直接返回普通 Markdown 文本。这必须被当成最终回复，
		// 而不是“模型没有返回 JSON”错误。
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{
			"role": "assistant", "content": "答案在 `answer` 文件里。",
		}}}})
	}))
	defer model.Close()
	if err := e.SaveModelSettings(Settings{Endpoint: model.URL, Model: "test"}, "", false); err != nil {
		t.Fatal(err)
	}
	k, err := e.Create(Request{Project: p, Goal: "what is in answer?"})
	if err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	task, err := e.Task(k)
	if err != nil || task.Status != "就绪" {
		t.Fatalf("%+v %v", task, err)
	}
	assistant := task.Messages[len(task.Messages)-1]
	if assistant.Text != "答案在 `answer` 文件里。" {
		t.Fatalf("plain reply not accepted: %q", assistant.Text)
	}
	if len(assistant.Steps) != 1 || assistant.Steps[0].Kind != "read" || !strings.Contains(assistant.Steps[0].Output, "local draft") {
		t.Fatalf("native tool step not recorded: %+v", assistant.Steps)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 2 {
		t.Fatalf("expected two model requests, got %d", len(requests))
	}
	if !strings.Contains(requests[0], `"tools"`) {
		t.Fatal("first request did not expose tools")
	}
	if !strings.Contains(requests[1], `"tool_call_id":"call_read_1"`) || !strings.Contains(requests[1], "local draft") {
		t.Fatalf("tool result not sent back: %s", requests[1])
	}
}

func TestFallsBackWhenToolsUnsupported(t *testing.T) {
	e := engine(t)
	p := fixture(t)
	var mu sync.Mutex
	requests := []string{}
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		requests = append(requests, string(body))
		mu.Unlock()
		if bytes.Contains(body, []byte(`"tools"`)) {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":{"message":"tools are not supported"}}`)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{
			"role": "assistant", "content": `{"reply":"fallback ok"}`,
		}}}})
	}))
	defer model.Close()
	if err := e.SaveModelSettings(Settings{Endpoint: model.URL, Model: "test"}, "", false); err != nil {
		t.Fatal(err)
	}
	k, err := e.Create(Request{Project: p, Goal: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	task, err := e.Task(k)
	if err != nil || task.Status != "就绪" {
		t.Fatalf("%+v %v", task, err)
	}
	assistant := task.Messages[len(task.Messages)-1]
	if assistant.Text != "fallback ok" {
		t.Fatalf("fallback reply: %q", assistant.Text)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 2 || !strings.Contains(requests[0], `"tools"`) || strings.Contains(requests[1], `"tools"`) {
		t.Fatalf("fallback requests not as expected: %d", len(requests))
	}
}

func TestDSMLResponseFallsBackToJSONProtocol(t *testing.T) {
	e := engine(t)
	p := fixture(t)
	var mu sync.Mutex
	requests := []string{}
	dsml := "<｜｜DSML｜｜ calls>\n<｜｜DSML｜｜ invoke name=\"read\":\"README.md\"}</｜｜DSML｜｜ parameter>\n</｜｜DSML｜｜ invoke>\n</｜｜DSML｜｜ calls>"
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		requests = append(requests, string(body))
		mu.Unlock()
		content := `{"reply":"dsml fallback ok"}`
		if bytes.Contains(body, []byte(`"tools"`)) {
			content = dsml
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{
			"role": "assistant", "content": content,
		}}}})
	}))
	defer model.Close()
	if err := e.SaveModelSettings(Settings{Endpoint: model.URL, Model: "test"}, "", false); err != nil {
		t.Fatal(err)
	}
	k, err := e.Create(Request{Project: p, Goal: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	e.wg.Wait()
	task, err := e.Task(k)
	if err != nil || task.Status != "就绪" {
		t.Fatalf("%+v %v", task, err)
	}
	assistant := task.Messages[len(task.Messages)-1]
	if assistant.Text != "dsml fallback ok" {
		t.Fatalf("dsml fallback reply: %q", assistant.Text)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 2 || !strings.Contains(requests[0], `"tools"`) || strings.Contains(requests[1], `"tools"`) {
		t.Fatalf("dsml fallback requests not as expected: %d", len(requests))
	}
}
