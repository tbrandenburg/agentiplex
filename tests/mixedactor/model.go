package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const architectStart = "mixed: start architecture"
const architectFinish = "mixed: conclude architecture"

type modelCall struct {
	ID, Type string
	Function struct{ Name, Arguments string }
}

type modelReply struct {
	Error   json.RawMessage
	Choices []struct {
		Message      json.RawMessage
		FinishReason string `json:"finish_reason"`
	}
}

// A small test-only inference loop in the independent A2A actor. It
// forwards actual MCP schemas and model-chosen calls; no tool is invoked
// automatically. It is not an Agentiplex execution adapter or coordinator.
func runArchitectModel(ctx context.Context, endpoint, model, phase string, discovered []*mcp.Tool,
	call func(string, map[string]any) (json.RawMessage, error)) (string, error) {
	var instructions, marker string
	var order []string
	switch phase {
	case architectStart:
		instructions = `You are the architect. Design for the synthetic requirement that communication loss must latch the stop condition until explicit reset. Use the actual MCP tools in this order: discover_agents with {"skill":""} (empty skill means no filter); put_state with namespace mixed, key requirement, value explicit-reset-required, revision 0; send_message with target developer, text exactly "mixed: implement requirement", idempotencyKey mixed-handover. Check each result before proceeding. After successful receipt, reply only "mixed started architect". Do not use any other tools, retry, or change the key.`
		marker = "mixed started architect"
		order = []string{"discover_agents", "put_state", "send_message"}
	case architectFinish:
		instructions = `You are the architect. Independently read the reviewer's verdict using get_state namespace mixed key verdict. Only if the actual stored verdict is approved-latched-reset, reply exactly "mixed finished architect". Otherwise report failure. Do not write state or send work.`
		marker = "mixed finished architect"
		order = []string{"get_state"}
	default:
		return "", errors.New("unexpected live architect phase")
	}
	var tools []any
	for _, name := range order {
		var found *mcp.Tool
		for _, tool := range discovered {
			if tool.Name == name {
				found = tool
				break
			}
		}
		if found == nil {
			return "", fmt.Errorf("required MCP schema missing: %s", name)
		}
		tools = append(tools, map[string]any{"type": "function", "function": map[string]any{"name": found.Name, "description": found.Description, "parameters": found.InputSchema}})
	}
	messages := []any{map[string]string{"role": "system", "content": instructions}, map[string]string{"role": "user", "content": phase}}
	client := &http.Client{Timeout: 45 * time.Second, Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	step := 0
	// One request per expected operation plus final response. The model
	// can batch calls, but it cannot request extra side effects.
	for round := 0; round <= len(order); round++ {
		payload, err := json.Marshal(map[string]any{"model": model, "messages": messages, "tools": tools, "tool_choice": "auto", "max_tokens": 1024})
		if err != nil {
			return "", errors.New("cannot encode inference request")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if err != nil {
			return "", errors.New("cannot construct inference request")
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return "", errors.New("Kilo architect transport failed")
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return "", fmt.Errorf("Kilo architect HTTP %d after activation", resp.StatusCode)
		}
		var reply modelReply
		err = json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&reply)
		resp.Body.Close()
		providerError := len(reply.Error) != 0 && string(reply.Error) != "null"
		if err != nil || len(reply.Choices) != 1 || providerError {
			return "", fmt.Errorf("invalid Kilo architect completion: json=%t choices=%d provider_error=%t", err == nil, len(reply.Choices), providerError)
		}
		choice := reply.Choices[0]
		var message struct {
			Role, Content string
			ToolCalls     []modelCall `json:"tool_calls"`
		}
		messageErr := json.Unmarshal(choice.Message, &message)
		if messageErr != nil || message.Role != "assistant" {
			return "", fmt.Errorf("invalid assistant message: json=%t assistant_role=%t", messageErr == nil, message.Role == "assistant")
		}
		if len(message.ToolCalls) == 0 {
			if choice.FinishReason != "stop" || step != len(order) || strings.TrimSpace(message.Content) != marker {
				return "", errors.New("architect stopped before verified collaboration or wrong final marker")
			}
			return marker, nil
		}
		if choice.FinishReason != "tool_calls" {
			return "", errors.New("incomplete architect tool call")
		}
		messages = append(messages, choice.Message)
		seen := map[string]bool{}
		for _, tc := range message.ToolCalls {
			if tc.ID == "" || seen[tc.ID] || tc.Type != "function" || step >= len(order) || tc.Function.Name != order[step] {
				return "", errors.New("unexpected architect tool identity or order")
			}
			seen[tc.ID] = true
			var args map[string]any
			argErr := json.Unmarshal([]byte(tc.Function.Arguments), &args)
			if argErr != nil || args == nil || !architectArgs(tc.Function.Name, args) {
				return "", fmt.Errorf("invalid model arguments for %s: json=%t object=%t fields=%d", tc.Function.Name, argErr == nil, args != nil, len(args))
			}
			raw, err := call(tc.Function.Name, args)
			if err != nil {
				return "", fmt.Errorf("architect MCP %s failed", tc.Function.Name)
			}
			switch tc.Function.Name {
			case "discover_agents":
				if !strings.Contains(string(raw), "developer") || !strings.Contains(string(raw), "reviewer") {
					return "", errors.New("mixed actors not discovered")
				}
			case "put_state":
				if !strings.Contains(string(raw), "explicit-reset-required") {
					return "", errors.New("requirement write failed")
				}
			case "send_message":
				var receipt struct{ ID string }
				if json.Unmarshal(raw, &receipt) != nil || receipt.ID != deliveryID("architect") {
					return "", errors.New("wrong architect receipt")
				}
			case "get_state":
				var entry struct {
					Namespace, Key, Value string
					Revision              uint64
				}
				if json.Unmarshal(raw, &entry) != nil || entry.Namespace != "mixed" || entry.Key != "verdict" || entry.Value != "approved-latched-reset" || entry.Revision == 0 {
					return "", errors.New("invalid actual verdict")
				}
			}
			step++
			messages = append(messages, map[string]string{"role": "tool", "tool_call_id": tc.ID, "content": string(raw)})
		}
	}
	return "", errors.New("architect inference budget exhausted")
}

// The disposable test allows only the intended state and delegation
// operation. Reject, never fix, incorrect model arguments.
func architectArgs(name string, a map[string]any) bool {
	switch name {
	case "discover_agents":
		return len(a) == 0 || (len(a) == 1 && a["skill"] == "")
	case "put_state":
		return len(a) == 4 && a["namespace"] == "mixed" && a["key"] == "requirement" && a["value"] == "explicit-reset-required" && a["revision"] == float64(0)
	case "send_message":
		return len(a) == 3 && a["target"] == "developer" && a["text"] == "mixed: implement requirement" && a["idempotencyKey"] == "mixed-handover"
	case "get_state":
		return len(a) == 2 && a["namespace"] == "mixed" && a["key"] == "verdict"
	default:
		return false
	}
}
