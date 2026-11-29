package ahpinterop

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/microsoft/agent-host-protocol/clients/go/ahp"
	"github.com/microsoft/agent-host-protocol/clients/go/ahptypes"
	"github.com/microsoft/agent-host-protocol/clients/go/ahpws"
)

// This is an external-host protocol test, not an Agentiplex adapter test.
// A missing host is a failure, never a skipped acceptance gate.
func TestNativeAHPInterop(t *testing.T) {
	endpoint, workspace := os.Getenv("AHP_TEST_URL"), os.Getenv("AHP_TEST_WORKSPACE")
	if endpoint == "" || !filepath.IsAbs(workspace) {
		t.Fatal("AHP_TEST_URL and absolute AHP_TEST_WORKSPACE are required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	operator := connect(t, ctx, endpoint)
	initialize(t, ctx, operator, "interop-operator")
	// Provision test resources as a separate operator. The execution client
	// only connects to existing chats; production must not create them.
	session := "ahp-session:/interop-session"
	workspaceURI := (&url.URL{Scheme: "file", Path: workspace}).String()
	check(t, operator.Request(ctx, "createSession", ahptypes.CreateSessionParams{
		Channel: session, WorkingDirectories: []string{workspaceURI},
	}, nil))
	a, b := "ahp-chat:/interop-a", "ahp-chat:/interop-b"
	for _, chat := range []string{a, b} {
		check(t, operator.Request(ctx, "createChat", ahptypes.CreateChatParams{
			Channel: session, Chat: chat,
		}, nil))
	}
	snap, sub, err := operator.Subscribe(ctx, session)
	check(t, err)
	if snap.Snapshot == nil || snap.Snapshot.State.Session == nil {
		t.Fatal("missing session snapshot")
	}
	catalog := map[string]bool{}
	for _, entry := range snap.Snapshot.State.Session.Chats {
		catalog[entry.Resource] = true
	}
	if !catalog[a] || !catalog[b] {
		t.Fatal("both independent chat URIs must belong to the existing session")
	}
	check(t, operator.Unsubscribe(ctx, session))
	sub.Close()

	executor := connect(t, ctx, endpoint)
	initialize(t, ctx, executor, "interop-executor")
	_, sa := subscribeChat(t, ctx, executor, a)
	_, sb := subscribeChat(t, ctx, executor, b)
	textA, textB := "Alpha independent response.", "Beta independent response."
	prompt := func(text string) string {
		return fmt.Sprintf("[AHP-TEST v1]\nRespond exactly with JSON: %q\nStream in exactly 20 chunks.\nWait 500 ms before every output chunk.\n[/AHP-TEST]", text)
	}
	start(t, ctx, executor, sa, "interop-executor", a, "turn-a", prompt(textA), false)
	start(t, ctx, executor, sb, "interop-executor", b, "turn-b", prompt(textB), false)

	// A second independent client observes both turns active before either
	// completes. This establishes overlap rather than merely two successes.
	ca, cb := snapshotChat(t, ctx, operator, a), snapshotChat(t, ctx, operator, b)
	if ca.ActiveTurn == nil || ca.ActiveTurn.Id != "turn-a" ||
		cb.ActiveTurn == nil || cb.ActiveTurn.Id != "turn-b" {
		t.Fatal("two chats in one session did not execute concurrently")
	}
	t.Log("two native chats active concurrently")

	// External contention: the second client tries to start a different
	// turn on an already active chat. Require authoritative rejection.
	_, competing := subscribeChat(t, ctx, operator, a)
	start(t, ctx, operator, competing, "interop-operator", a, "turn-competing", "must not execute", true)
	check(t, operator.Unsubscribe(ctx, a))
	t.Log("competing client received authoritative rejection")

	before, _ := subscribeChat(t, ctx, executor, a)
	if before.State.Chat.ActiveTurn == nil || before.State.Chat.ActiveTurn.Id != "turn-a" {
		t.Fatal("expected original turn active immediately before disconnect")
	}
	check(t, executor.Shutdown(ctx))

	// Reconnect with the same client identity and last authoritative sequence.
	// No dispatch occurs on the replacement connection.
	reconnected := connect(t, ctx, endpoint)
	recovery, err := reconnected.Reconnect(ctx, "interop-executor", before.FromSeq, []string{a, b})
	check(t, err)
	if recovery == nil {
		t.Fatal("missing reconnect result")
	}
	switch result := recovery.Value.(type) {
	case *ahptypes.ReconnectReplayResult:
		if len(result.Missing) != 0 {
			t.Fatalf("reconnect lost resources: %v", result.Missing)
		}
	case *ahptypes.ReconnectSnapshotResult:
		found := map[string]bool{}
		for _, snapshot := range result.Snapshots {
			found[snapshot.Resource] = true
		}
		if !found[a] || !found[b] {
			t.Fatal("reconnect snapshot omitted a subscribed chat")
		}
	default:
		t.Fatalf("unknown reconnect response: %T", recovery.Value)
	}
	finish(t, ctx, reconnected, a, "turn-a", textA, 1)
	finish(t, ctx, reconnected, b, "turn-b", textB, 1)
	t.Log("reconnected and observed exactly one completed turn per chat, without redispatch")

	// Permission intervention: a deterministic native shell tool must stop
	// at the host's approval request. Only the separate test operator denies.
	marker := filepath.Join(workspace, "ahp-denial-marker")
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("permission test marker already exists or workspace is inaccessible")
	}
	_, permissionSub := subscribeChat(t, ctx, reconnected, a)
	permissionPrompt := "[AHP-TEST v2]\nCall tool run_shell with JSON: {\"command\":\"touch ahp-denial-marker\"}\nRespond exactly after tools with JSON: \"denial observed\".\n[/AHP-TEST]"
	start(t, ctx, reconnected, permissionSub, "interop-executor", a, "turn-permission", permissionPrompt, false)
	var toolID string
	wait(t, ctx, func() bool {
		state := snapshotChat(t, ctx, operator, a)
		if state.ActiveTurn == nil {
			t.Fatal("permission turn finished without waiting for approval")
		}
		if state.ActiveTurn.Id != "turn-permission" {
			t.Fatal("permission turn correlation changed")
		}
		for _, part := range state.ActiveTurn.ResponseParts {
			if tool, ok := part.Value.(*ahptypes.ToolCallResponsePart); ok {
				if pending, ok := tool.ToolCall.Value.(*ahptypes.ToolCallPendingConfirmationState); ok {
					toolID = pending.ToolCallId
					return toolID != ""
				}
			}
		}
		return false
	})
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("native tool ran before approval")
	}
	_, denySub := subscribeChat(t, ctx, operator, a)
	denied := ahptypes.ToolCallCancellationReasonDenied
	handle, err := operator.Dispatch(ctx, a, ahptypes.StateAction{Value: &ahptypes.ChatToolCallConfirmedAction{
		Type: ahptypes.ActionTypeChatToolCallConfirmed, TurnId: "turn-permission",
		ToolCallId: toolID, Approved: false, Reason: &denied,
	}})
	check(t, err)
	echo(t, ctx, denySub, "interop-operator", a, handle.ClientSeq, false)
	finish(t, ctx, reconnected, a, "turn-permission", "denial observed", 2)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("denied native tool executed")
	}
	t.Log("native permission request observed; explicitly denied by test operator; no side effect")
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func connect(t *testing.T, ctx context.Context, endpoint string) *ahp.Client {
	t.Helper()
	transport, err := ahpws.Connect(ctx, endpoint)
	check(t, err)
	client, err := ahp.Connect(ctx, transport, ahp.DefaultConfig())
	check(t, err)
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = client.Shutdown(c)
	})
	return client
}

func initialize(t *testing.T, ctx context.Context, client *ahp.Client, id string) {
	t.Helper()
	result, err := client.Initialize(ctx, id, ahptypes.SupportedProtocolVersions(), nil)
	check(t, err)
	if result.ProtocolVersion != "1.0.0" {
		t.Fatalf("expected AHP 1.0.0, negotiated %q", result.ProtocolVersion)
	}
	t.Logf("negotiated AHP %s", result.ProtocolVersion)
}

func subscribeChat(t *testing.T, ctx context.Context, client *ahp.Client, chat string) (*ahptypes.Snapshot, *ahp.Subscription) {
	t.Helper()
	result, subscription, err := client.Subscribe(ctx, chat)
	check(t, err)
	if result.Snapshot == nil || result.Snapshot.Resource != chat ||
		result.Snapshot.State.Chat == nil || result.Snapshot.State.Chat.Resource != chat {
		t.Fatalf("invalid authoritative snapshot for %s", chat)
	}
	return result.Snapshot, subscription
}

func snapshotChat(t *testing.T, ctx context.Context, client *ahp.Client, chat string) *ahptypes.ChatState {
	t.Helper()
	snapshot, _ := subscribeChat(t, ctx, client, chat)
	check(t, client.Unsubscribe(ctx, chat))
	return snapshot.State.Chat
}

func start(t *testing.T, ctx context.Context, client *ahp.Client, sub *ahp.Subscription, clientID, chat, turn, text string, rejected bool) {
	t.Helper()
	handle, err := client.Dispatch(ctx, chat, ahptypes.StateAction{Value: &ahptypes.ChatTurnStartedAction{
		Type: ahptypes.ActionTypeChatTurnStarted, TurnId: turn, StartedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Message: ahptypes.Message{Text: text, Origin: ahptypes.MessageOrigin{Kind: ahptypes.MessageKindUser}},
	}})
	check(t, err)
	envelope := echo(t, ctx, sub, clientID, chat, handle.ClientSeq, rejected)
	started, ok := envelope.Action.Value.(*ahptypes.ChatTurnStartedAction)
	if !ok || started.TurnId != turn {
		t.Fatal("authoritative action did not correlate exact turn ID")
	}
}

func echo(t *testing.T, ctx context.Context, sub *ahp.Subscription, clientID, chat string, seq int64, rejected bool) ahptypes.ActionEnvelope {
	t.Helper()
	for {
		select {
		case <-ctx.Done():
			t.Fatal("authoritative action echo not observed:", ctx.Err())
		case event, open := <-sub.Events():
			if !open {
				t.Fatal("subscription closed before authoritative echo")
			}
			action, ok := event.(ahp.SubscriptionEventAction)
			if !ok {
				continue
			}
			e := action.Envelope
			if e.Channel != chat || e.Origin == nil || e.Origin.ClientId != clientID || e.Origin.ClientSeq != seq {
				continue
			}
			if (e.RejectionReason != nil) != rejected {
				t.Fatalf("unexpected authoritative acceptance/rejection for %s", chat)
			}
			if rejected && *e.RejectionReason == "" {
				t.Fatal("empty rejection reason")
			}
			return e
		}
	}
}

func wait(t *testing.T, ctx context.Context, predicate func() bool) {
	t.Helper()
	for {
		if predicate() {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("authoritative state not observed:", ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func finish(t *testing.T, ctx context.Context, client *ahp.Client, chat, id, text string, count int) {
	t.Helper()
	wait(t, ctx, func() bool {
		state := snapshotChat(t, ctx, client, chat)
		for _, turn := range state.Turns {
			if turn.Id != id {
				continue
			}
			if turn.State != ahptypes.TurnStateComplete {
				t.Fatalf("turn %s ended in %s", id, turn.State)
			}
			var output strings.Builder
			for _, part := range turn.ResponseParts {
				if markdown, ok := part.Value.(*ahptypes.MarkdownResponsePart); ok {
					output.WriteString(markdown.Content)
				}
			}
			if output.String() != text || len(state.Turns) != count || state.ActiveTurn != nil || len(state.QueuedMessages) != 0 {
				t.Fatalf("unexpected output, duplicate, queued or active turn in %s", chat)
			}
			return true
		}
		return false
	})
}
