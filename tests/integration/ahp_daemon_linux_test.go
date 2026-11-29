//go:build linux

package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/microsoft/agent-host-protocol/clients/go/ahp"
	"github.com/microsoft/agent-host-protocol/clients/go/ahptypes"
	"github.com/microsoft/agent-host-protocol/clients/go/ahpws"
	"github.com/tbrandenburg/agentiplex/core"
)

// A real upstream host is independently started by the permanent AHP job.
// Neither the host nor the inference fixture is an Agentiplex component.
func TestDaemonNativeAHP(t *testing.T) {
	if os.Getenv("AGENTIPLEX_LIVE_AHP") != "1" {
		t.Skip("requires dedicated native AHP workflow")
	}
	host, workspace := os.Getenv("AHP_TEST_URL"), os.Getenv("AHP_TEST_WORKSPACE")
	if host == "" || !filepath.IsAbs(workspace) {
		t.Fatal("live AHP host and workspace required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	wire, err := ahpws.Connect(ctx, host)
	check(err)
	op, err := ahp.Connect(ctx, wire, ahp.DefaultConfig())
	check(err)
	defer func() {
		stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = op.Shutdown(stop)
	}()
	const operator = "agentiplex-daemon-test-operator"
	_, err = op.Initialize(ctx, operator, []string{"1.0.0"}, nil)
	check(err)
	session := "ahp-session:/agentiplex-daemon-test"
	chatA, chatB := "ahp-chat:/agentiplex-daemon-a", "ahp-chat:/agentiplex-daemon-b"
	workspaceURI := (&url.URL{Scheme: "file", Path: workspace}).String()
	check(op.Request(ctx, "createSession", ahptypes.CreateSessionParams{
		Channel: session, WorkingDirectories: []string{workspaceURI},
	}, nil))
	for _, chat := range []string{chatA, chatB} {
		check(op.Request(ctx, "createChat", ahptypes.CreateChatParams{Channel: session, Chat: chat}, nil))
	}
	snapshot := func(chat string) *ahptypes.ChatState {
		t.Helper()
		s, _, err := op.Subscribe(ctx, chat)
		check(err)
		if s.Snapshot == nil || s.Snapshot.State.Chat == nil || s.Snapshot.Resource != chat {
			t.Fatal("missing native chat state")
		}
		check(op.Unsubscribe(ctx, chat))
		return s.Snapshot.State.Chat
	}
	dir := t.TempDir()
	bin, cli := filepath.Join(dir, "agentiplexd"), filepath.Join(dir, "agentiplex")
	for _, build := range []struct{ path, pkg string }{{bin, "agentiplexd"}, {cli, "agentiplex"}} {
		if out, err := exec.CommandContext(ctx, "go", "build", "-mod=readonly", "-o", build.path, "github.com/tbrandenburg/agentiplex/cmd/"+build.pkg).CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", build.pkg, err, out)
		}
	}
	configPath := filepath.Join(dir, "config.yaml")
	config := fmt.Sprintf("server:\n  listen: '127.0.0.1:0'\nbroker:\n  storage: %q\nobservability:\n  dashboard: false\nregistry:\n  health_interval: 0s\n  agents:\n    reviewer: {ahp_host: %q, ahp_chat: %q}\n    alias: {ahp_host: %q, ahp_chat: %q}\n    expert: {ahp_host: %q, ahp_chat: %q}\ndelivery:\n  timeout: 8s\n  retry_delay: 1s\n  task_poll_interval: 1s\n  workers: 4\n", filepath.Join(dir, "data"), host, chatA, host, chatA, host, chatB)
	check(os.WriteFile(configPath, []byte(config), 0600))
	api, cmd := startDaemon(t, bin, configPath)
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })

	roster := func() map[string]core.Agent {
		t.Helper()
		out, err := exec.CommandContext(ctx, cli, "--server", api, "agents", "list").CombinedOutput()
		if err != nil {
			t.Fatalf("CLI roster: %v %s", err, out)
		}
		var agents []core.Agent
		check(json.Unmarshal(out, &agents))
		result := map[string]core.Agent{}
		for _, a := range agents {
			if a.Protocol != "ahp" || a.Endpoint == "" || a.Capacity == "" {
				t.Fatalf("invalid AHP registration: %+v", a)
			}
			result[a.ID] = a
		}
		if len(result) != 3 || result["reviewer"].Capacity != result["alias"].Capacity ||
			result["reviewer"].Capacity == result["expert"].Capacity {
			t.Fatal("same-chat aliases must share capacity and independent chats must not")
		}
		return result
	}
	before := roster()
	submit := func(target, text, key string) core.Delivery {
		t.Helper()
		var d core.Delivery
		if code := call(t, "POST", api+"/api/v1/messages", map[string]string{
			"target": target, "text": text, "idempotencyKey": key,
		}, &d); code != 202 || d.ID == "" {
			t.Fatalf("admission %s: %d %+v", target, code, d)
		}
		return d
	}
	get := func(id string) core.Delivery {
		t.Helper()
		var d core.Delivery
		if code := call(t, "GET", api+"/api/v1/deliveries/"+id, nil, &d); code != 200 {
			t.Fatalf("delivery lookup: %d", code)
		}
		return d
	}
	wait := func(id, state string) core.Delivery {
		t.Helper()
		var d core.Delivery
		acpEventually(t, state+" "+id, func() bool {
			d = get(id)
			if d.State != state && (d.State == "failed" || d.State == "uncertain" || d.State == "completed") {
				t.Fatalf("unexpected terminal delivery: %+v, want %s", d, state)
			}
			return d.State == state
		})
		return d
	}
	prompt := func(answer string, slow bool) string {
		extra := ""
		if slow {
			extra = "\nStream in exactly 20 chunks.\nWait 650 ms before every output chunk."
		}
		return fmt.Sprintf("[AHP-TEST v1]\nRespond exactly with JSON: %q%s\n[/AHP-TEST]", answer, extra)
	}
	answerA, answerB := "Reviewer independent response.", "Expert independent response."
	a := submit("reviewer", prompt(answerA, true), "long-a")
	b := submit("expert", prompt(answerB, true), "long-b")
	a, b = wait(a.ID, "accepted"), wait(b.ID, "accepted")
	if a.TaskID == "" || b.TaskID == "" || a.TaskID == b.TaskID || a.ContextID != chatA || b.ContextID != chatB {
		t.Fatalf("invalid persisted native references: %+v %+v", a, b)
	}
	sa, sb := snapshot(chatA), snapshot(chatB)
	if sa.ActiveTurn == nil || sa.ActiveTurn.Id != a.TaskID || sb.ActiveTurn == nil || sb.ActiveTurn.Id != b.TaskID {
		t.Fatal("independent native chats did not overlap with exact persisted turn IDs")
	}
	alias := submit("alias", prompt("Alias serialized response.", false), "alias")
	if d := get(alias.ID); d.State != "queued" && d.State != "preparing" {
		t.Fatalf("same-chat alias bypassed local capacity: %+v", d)
	}
	t.Log("daemon persisted two independent accepted native turns; alias queued behind same chat")

	// Kill only Agentiplex. The external host and its active turns survive.
	check(cmd.Process.Kill())
	_ = cmd.Wait()
	api, cmd = startDaemon(t, bin, configPath)
	after := roster()
	for id, agent := range before {
		if !after[id].UpdatedAt.Equal(agent.UpdatedAt) || after[id].Endpoint != agent.Endpoint || after[id].Capacity != agent.Capacity {
			t.Fatalf("static binding changed on restart: %s", id)
		}
	}
	completed := func(d core.Delivery, text string) core.Delivery {
		t.Helper()
		got := wait(d.ID, "completed")
		if (d.TaskID != "" && got.TaskID != d.TaskID) || got.TaskID == "" {
			t.Fatalf("native ref changed: %+v", got)
		}
		var native ahptypes.Turn
		check(json.Unmarshal(got.Result, &native))
		var output strings.Builder
		for _, part := range native.ResponseParts {
			if markdown, ok := part.Value.(*ahptypes.MarkdownResponsePart); ok {
				output.WriteString(markdown.Content)
			}
		}
		if native.Id != got.TaskID || native.State != ahptypes.TurnStateComplete || output.String() != text {
			t.Fatalf("wrong native result: %+v %q", native, output.String())
		}
		return got
	}
	completed(a, answerA)
	completed(b, answerB)
	alias = completed(alias, "Alias serialized response.")
	if len(snapshot(chatA).Turns) != 2 || len(snapshot(chatB).Turns) != 1 {
		t.Fatal("daemon restart duplicated, lost or redirected a turn")
	}
	retry := submit("reviewer", prompt(answerA, true), "long-a")
	if retry.ID != a.ID || retry.TaskID != a.TaskID || retry.State != "completed" {
		t.Fatal("idempotent retry did not return original native turn")
	}
	t.Log("SIGKILL restart recovered exact native turns without resubmission; alias then completed")

	// Exercise the real CLI completion path against a native chat.
	out, err := exec.CommandContext(ctx, cli, "--server", api, "send", "expert",
		prompt("CLI native response.", false), "--wait", "--idempotency-key", "cli-native").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "CLI native response.") {
		t.Fatalf("native CLI: %v\n%s", err, out)
	}
	if len(snapshot(chatB).Turns) != 2 {
		t.Fatal("CLI did not execute exactly once")
	}

	// A pending permission stays accepted and retains its local reservation.
	marker := filepath.Join(workspace, "daemon-ahp-denied")
	permissionPrompt := "[AHP-TEST v2]\nCall tool run_shell with JSON: {\"command\":\"touch daemon-ahp-denied\"}\nRespond exactly after tools with JSON: \"native denial observed\".\n[/AHP-TEST]"
	permission := submit("reviewer", permissionPrompt, "permission")
	var held core.Delivery
	acpEventually(t, "native permission intervention", func() bool {
		held = get(permission.ID)
		if held.State == "completed" || held.State == "failed" || held.State == "uncertain" {
			t.Fatalf("permission did not remain accepted: %+v", held)
		}
		return held.State == "accepted" && strings.Contains(held.Detail, "permission required")
	})
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("permission side effect before approval")
	}
	queued := submit("alias", prompt("After permission response.", false), "after-permission")
	if d := get(queued.ID); d.State != "queued" {
		t.Fatalf("permission released capacity prematurely: %+v", d)
	}
	deny := func(chat, turnID string) {
		t.Helper()
		s, sub, err := op.Subscribe(ctx, chat)
		check(err)
		if s.Snapshot == nil || s.Snapshot.State.Chat == nil {
			t.Fatal("permission chat missing")
		}
		turn := s.Snapshot.State.Chat.ActiveTurn
		if turn == nil || turn.Id != turnID {
			t.Fatal("wrong native permission turn")
		}
		toolID := ""
		for _, part := range turn.ResponseParts {
			if tool, ok := part.Value.(*ahptypes.ToolCallResponsePart); ok {
				if pending, ok := tool.ToolCall.Value.(*ahptypes.ToolCallPendingConfirmationState); ok {
					toolID = pending.ToolCallId
				}
			}
		}
		if toolID == "" {
			t.Fatal("native permission not pending")
		}
		reason := ahptypes.ToolCallCancellationReasonDenied
		handle, err := op.Dispatch(ctx, chat, ahptypes.StateAction{Value: &ahptypes.ChatToolCallConfirmedAction{
			Type: ahptypes.ActionTypeChatToolCallConfirmed, TurnId: turnID, ToolCallId: toolID, Approved: false, Reason: &reason,
		}})
		check(err)
		for {
			select {
			case <-ctx.Done():
				t.Fatal("denial echo unavailable")
			case event, open := <-sub.Events():
				if !open {
					t.Fatal("operator subscription closed")
				}
				action, ok := event.(ahp.SubscriptionEventAction)
				if !ok || action.Envelope.Origin == nil || action.Envelope.Origin.ClientId != operator || action.Envelope.Origin.ClientSeq != handle.ClientSeq {
					continue
				}
				if action.Envelope.RejectionReason != nil {
					t.Fatal("operator denial rejected")
				}
				check(op.Unsubscribe(ctx, chat))
				return
			}
		}
	}
	deny(chatA, held.TaskID)
	completed(held, "native denial observed")
	completed(queued, "After permission response.")
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("denied tool executed")
	}
	t.Log("permission held accepted capacity; only external operator denied; no filesystem side effect")

	// External client owns an active turn. Agentiplex must not queue, steer,
	// cancel or otherwise modify it. No new turn is submitted to a busy chat.
	_, externalSub, err := op.Subscribe(ctx, chatA)
	check(err)
	const externalID = "external-native-turn"
	handle, err := op.Dispatch(ctx, chatA, ahptypes.StateAction{Value: &ahptypes.ChatTurnStartedAction{
		Type: ahptypes.ActionTypeChatTurnStarted, TurnId: externalID, StartedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Message: ahptypes.Message{Text: permissionPrompt, Origin: ahptypes.MessageOrigin{Kind: ahptypes.MessageKindUser}},
	}})
	check(err)
	externalAccepted := false
	for !externalAccepted {
		select {
		case <-ctx.Done():
			t.Fatal("external acceptance unavailable")
		case event, open := <-externalSub.Events():
			if !open {
				t.Fatal("external subscription closed")
			}
			if a, ok := event.(ahp.SubscriptionEventAction); ok && a.Envelope.Origin != nil &&
				a.Envelope.Origin.ClientId == operator && a.Envelope.Origin.ClientSeq == handle.ClientSeq {
				if a.Envelope.RejectionReason != nil {
					t.Fatal("external start rejected")
				}
				externalAccepted = true
			}
		}
	}
	check(op.Unsubscribe(ctx, chatA))
	acpEventually(t, "external permission pending", func() bool {
		s := snapshot(chatA)
		if s.ActiveTurn == nil || s.ActiveTurn.Id != externalID {
			t.Fatal("external turn lost")
		}
		for _, part := range s.ActiveTurn.ResponseParts {
			if tool, ok := part.Value.(*ahptypes.ToolCallResponsePart); ok {
				if _, ok := tool.ToolCall.Value.(*ahptypes.ToolCallPendingConfirmationState); ok {
					return true
				}
			}
		}
		return false
	})
	busy := submit("reviewer", "must never reach external host", "externally-busy")
	busy = wait(busy.ID, "failed")
	if busy.TaskID != "" || !strings.Contains(busy.Detail, "no turn submitted") {
		t.Fatalf("incorrect busy outcome: %+v", busy)
	}
	state := snapshot(chatA)
	if state.ActiveTurn == nil || state.ActiveTurn.Id != externalID || len(state.QueuedMessages) != 0 ||
		state.SteeringMessage != nil || len(state.Turns) != 4 {
		t.Fatal("external active turn was modified")
	}
	deny(chatA, externalID)
	acpEventually(t, "external turn completed", func() bool {
		state := snapshot(chatA)
		return state.ActiveTurn == nil && len(state.Turns) == 5 && state.Turns[4].Id == externalID
	})
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("external denied tool executed")
	}
	t.Log("externally busy chat rejected local activation without hijack or extra queue")
	check(cmd.Process.Kill())
	_ = cmd.Wait()
	// Persisted identities cannot be edited to point at another native chat.
	changed := strings.Replace(config, fmt.Sprintf("reviewer: {ahp_host: %q, ahp_chat: %q}", host, chatA),
		fmt.Sprintf("reviewer: {ahp_host: %q, ahp_chat: %q}", host, chatB), 1)
	if changed == config {
		t.Fatal("retarget test did not edit config")
	}
	check(os.WriteFile(configPath, []byte(changed), 0600))
	out, err = exec.CommandContext(ctx, bin, "--config", configPath).CombinedOutput()
	if err == nil || !strings.Contains(string(out), "refusing to retarget") {
		t.Fatalf("persisted AHP retarget accepted: %v %s", err, out)
	}
	t.Log("persisted chat binding cannot be retargeted")
}
