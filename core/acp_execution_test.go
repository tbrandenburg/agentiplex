package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	native "github.com/tbrandenburg/agentiplex/internal/adapters/acp"
	"github.com/tbrandenburg/agentiplex/internal/adapters/execution"
)

// A wire fixture, not an execution adapter mock. The test binary runs once
// as an ACP subprocess and interleaves session/update notifications. No model
// or network access is required.
func TestACPWireFixture(t *testing.T) {
	if len(os.Args) == 0 || os.Args[len(os.Args)-1] != "agentiplex-acp-fixture" {
		return
	}
	dec, enc := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	type request struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Cwd       string `json:"cwd"`
			SessionID string `json:"sessionId"`
			Prompt    []struct {
				Text string `json:"text"`
			} `json:"prompt"`
		} `json:"params"`
	}
	reply := func(id json.RawMessage, result any) {
		if err := enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result}); err != nil {
			os.Exit(2)
		}
	}
	update := func(id, text string) {
		if err := enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": id, "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": text}}}}); err != nil {
			os.Exit(2)
		}
	}
	counts := map[string]int{}
	var held json.RawMessage
	next := 0
	for {
		var q request
		if err := dec.Decode(&q); err != nil {
			os.Exit(0)
		}
		switch q.Method {
		case "initialize":
			reply(q.ID, map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{"loadSession": true}, "authMethods": []any{}})
		case "session/new":
			if strings.HasSuffix(q.Params.Cwd, "/ambiguous") {
				os.Exit(3)
			} // dies mid-RPC: outcome unknown
			next++
			reply(q.ID, map[string]any{"sessionId": fmt.Sprintf("s-%d", next)})
		case "session/load":
			update(q.Params.SessionID, "loaded history (not new output)")
			reply(q.ID, map[string]any{})
		case "session/prompt":
			id := q.Params.SessionID
			counts[id]++
			text := q.Params.Prompt[0].Text
			update(id, fmt.Sprintf("%s:%d:", id, counts[id]))
			update(id, text)
			if text == "hold" {
				held = q.ID
				continue
			}
			reply(q.ID, map[string]any{"stopReason": "end_turn"})
			if text == "release" && held != nil {
				reply(held, map[string]any{"stopReason": "end_turn"})
				held = nil
			}
		default:
			if len(q.ID) > 0 {
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": q.ID, "error": map[string]any{"code": -32601, "message": "method not found"}})
			}
		}
	}
}

func startACPFixture(t *testing.T) *native.Runtime {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r, err := native.Start(ctx, "fixture", exec.Command(os.Args[0], "-test.run=^TestACPWireFixture$", "--", "agentiplex-acp-fixture"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	return r
}

func TestNativeACPSessions(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	r := startACPFixture(t)
	cfg := DefaultConfig()
	cfg.Storage = t.TempDir()
	cfg.Workers = 1
	cfg.HealthInterval = 0
	cfg.RetryDelay = time.Second
	cfg.TaskPollInterval = time.Second
	b, err := openWithAdapters(ctx, cfg, map[string]execution.Adapter{"acp": r})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	for _, id := range []string{"lead", "expert", "critic"} {
		target, err := r.NewSession(ctx, t.TempDir(), execution.Metadata{Name: id, Description: "ACP wire fixture"})
		if err != nil {
			t.Fatal(err)
		}
		a, err := b.register(ctx, id, "acp", target)
		if err != nil || a.Protocol != "acp" || len(a.Card) != 0 {
			t.Fatalf("register: %+v %v", a, err)
		}
	}
	send := func(id, text string) Delivery {
		d, err := b.Send(ctx, id, text, id+"-"+text)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	lead := send("lead", "hold")
	waitBindingState(t, b, lead.ID, "accepted")
	expert := send("expert", "expert")
	got := waitBindingState(t, b, expert.ID, "completed")
	if !strings.Contains(string(got.Result), "s-2:1:expert") {
		t.Fatalf("expert result: %s", got.Result)
	}
	if d, err := b.Delivery(lead.ID); err != nil || d.State != "accepted" {
		t.Fatalf("lead not still active: %+v %v", d, err)
	}
	critic := send("critic", "release")
	got = waitBindingState(t, b, critic.ID, "completed")
	if !strings.Contains(string(got.Result), "s-3:1:release") {
		t.Fatalf("critic result: %s", got.Result)
	}
	got = waitBindingState(t, b, lead.ID, "completed")
	if !strings.Contains(string(got.Result), "s-1:1:hold") {
		t.Fatalf("lead result: %s", got.Result)
	}
	got = waitBindingState(t, b, send("lead", "again").ID, "completed")
	if !strings.Contains(string(got.Result), "s-1:2:again") {
		t.Fatalf("session history not retained: %s", got.Result)
	}
}

func TestACPReloadDoesNotReplayUnknownTurn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	r := startACPFixture(t)
	cwd := t.TempDir()
	meta := execution.Metadata{Name: "lead", Description: "fixture"}
	target, err := r.NewSession(ctx, cwd, meta)
	if err != nil {
		t.Fatal(err)
	}
	result, err := r.Submit(ctx, execution.Request{Target: target, ID: "delivery-one", Text: "hold"})
	if err != nil || result.State != "accepted" {
		t.Fatalf("submit: %+v %v", result, err)
	}
	if _, err = r.Submit(ctx, execution.Request{Target: target, ID: "delivery-two", Text: "another"}); err == nil {
		t.Fatal("overlapping prompt accepted")
	}
	ref := execution.Ref{Target: target, ID: result.ID}
	r.Close()
	recovered := startACPFixture(t)
	loaded, err := recovered.LoadSession(ctx, cwd, result.ContextID, meta)
	if err != nil || loaded != target {
		t.Fatalf("load: %s %v", loaded, err)
	}
	if _, err = recovered.Observe(ctx, ref); !errors.Is(err, execution.ErrLost) {
		t.Fatalf("old prompt falsely recovered: %v", err)
	}
}
