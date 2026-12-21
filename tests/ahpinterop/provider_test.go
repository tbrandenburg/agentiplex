package ahpinterop

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

const kiloBase = "https://ai-gateway.kilo.ai/api/v1"
const defaultKiloModel = "nvidia/nemotron-3.5-super-vl:free"

func kiloModel(t *testing.T) string {
	t.Helper()
	m := os.Getenv("AHP_KILO_MODEL")
	if m == "" {
		m = defaultKiloModel
	}
	if !strings.HasSuffix(m, ":free") || strings.ContainsAny(m, " \t\r\n") {
		t.Fatal("only an explicitly free fixed Kilo model is permitted")
	}
	return m
}

type kiloToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type kiloCompletion struct {
	Error   json.RawMessage `json:"error"`
	Choices []struct {
		Message struct {
			Content   string         `json:"content"`
			ToolCalls []kiloToolCall `json:"tool_calls"`
		} `json:"message"`
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
}

// No bearer, fallback, private data or retry. Only a confirmed HTTP 429 on
// the initial anonymous probe may skip live execution before any native turn.
// All other failures remain failures; the deterministic contract is mandatory.
func TestKiloAnonymousInference(t *testing.T) {
	if os.Getenv("AHPD_TEST_MODE") != "live" {
		t.Skip("manual free-provider experiment")
	}
	kiloProbe(t)
}

func kiloProbe(t *testing.T) {
	t.Helper()
	model := kiloModel(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	client := &http.Client{
		Timeout:       75 * time.Second,
		Transport:     &http.Transport{},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer client.CloseIdleConnections()
	req := func(payload map[string]any, initial bool) *http.Response {
		t.Helper()
		raw, err := json.Marshal(payload)
		check(t, err)
		r, err := http.NewRequestWithContext(ctx, http.MethodPost, kiloBase+"/chat/completions", bytes.NewReader(raw))
		check(t, err)
		r.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(r)
		check(t, err)
		if initial && resp.StatusCode == http.StatusTooManyRequests {
			// Only bounded numeric diagnostics, never raw provider bodies or headers.
			var diagnostic struct {
				Error struct{ Code json.RawMessage }
			}
			_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&diagnostic)
			var code int
			if json.Unmarshal(diagnostic.Error.Code, &code) == nil {
				t.Logf("Kilo rate-limit error code: %d", code)
			}
			var seconds int
			if _, err := fmt.Sscan(resp.Header.Get("Retry-After"), &seconds); err == nil && seconds >= 0 {
				t.Logf("Kilo Retry-After seconds: %d", seconds)
			}
			resp.Body.Close()
			t.Skip("Kilo initial anonymous probe HTTP 429; live native execution not started")
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			t.Fatalf("anonymous Kilo request failed: HTTP %d (no retry/fallback)", resp.StatusCode)
		}
		return resp
	}
	tools := []any{map[string]any{
		"type": "function",
		"function": map[string]any{
			"name":        "read_marker",
			"description": "Read the synthetic marker identified by key foundation.",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key": map[string]any{"type": "string", "enum": []string{"foundation"}},
				},
				"required":             []string{"key"},
				"additionalProperties": false,
			},
		},
	}}
	messages := []any{map[string]any{
		"role": "user", "content": "Call read_marker exactly once with the argument key set to foundation. After receiving its result, reply only with that result.",
	}}
	resp := req(map[string]any{
		"model": model, "messages": messages, "tools": tools,
		"tool_choice": "required", "max_tokens": 1024,
	}, true)
	var first kiloCompletion
	err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&first)
	resp.Body.Close()
	check(t, err)
	if len(first.Error) != 0 && string(first.Error) != "null" {
		t.Fatal("provider returned a completion error")
	}
	if len(first.Choices) != 1 || len(first.Choices[0].Message.ToolCalls) != 1 ||
		first.Choices[0].FinishReason != "tool_calls" {
		t.Fatal("expected exactly one completed function call")
	}
	call := first.Choices[0].Message.ToolCalls[0]
	if call.ID == "" || call.Type != "function" || call.Function.Name != "read_marker" {
		t.Fatal("unexpected function identity")
	}
	// Nonempty, explicit required arguments mirror real MCP tool schemas.
	// Never normalize or supply missing arguments on the model's behalf.
	var args map[string]any
	if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil {
		t.Fatalf("function arguments not valid JSON object: %v", err)
	}
	if len(args) != 1 || args["key"] != "foundation" {
		t.Fatalf("function argument mismatch: expected exactly key=foundation; fields=%d, keyMatches=%t, null=%t",
			len(args), args["key"] == "foundation", args == nil)
	}
	t.Log("anonymous Kilo returned a function call with exact required arguments")
	marker := fmt.Sprintf("foundation-%d", time.Now().UnixNano())
	messages = append(messages,
		map[string]any{"role": "assistant", "content": first.Choices[0].Message.Content, "tool_calls": []kiloToolCall{call}},
		map[string]any{"role": "tool", "tool_call_id": call.ID, "content": marker},
	)
	resp = req(map[string]any{
		"model": model, "messages": messages, "tools": tools,
		"tool_choice": "none", "stream": true, "max_tokens": 1024,
	}, false)
	defer resp.Body.Close()
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatal("provider did not return SSE")
	}
	scan := bufio.NewScanner(io.LimitReader(resp.Body, 4<<20))
	scan.Buffer(make([]byte, 4096), 1<<20)
	var output strings.Builder
	done, stopped := false, false
	for scan.Scan() {
		line := scan.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			done = true
			break
		}
		var chunk kiloCompletion
		check(t, json.Unmarshal([]byte(data), &chunk))
		if len(chunk.Error) != 0 && string(chunk.Error) != "null" {
			t.Fatal("provider returned a streaming error")
		}
		for _, choice := range chunk.Choices {
			output.WriteString(choice.Delta.Content)
			if choice.FinishReason == "stop" {
				stopped = true
			}
		}
	}
	check(t, scan.Err())
	if !done || !stopped || strings.TrimSpace(output.String()) != marker {
		t.Fatalf("stream did not return exact tool result: done=%t stop=%t outputBytes=%d expectedBytes=%d", done, stopped, len(output.String()), len(marker))
	}
	t.Logf("anonymous Kilo inference verified: %s; function call and streamed tool-result round trip", model)
}
