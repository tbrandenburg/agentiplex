package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2aclient"
	"github.com/a2aproject/a2a-go/v2/a2aclient/agentcard"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
	"github.com/tbrandenburg/agentiplex/core"
	"github.com/tbrandenburg/agentiplex/internal/api"
)

func ingressClient(t *testing.T, b *core.Bus) (*httptest.Server, *a2aclient.Client) {
	t.Helper()
	s := httptest.NewUnstartedServer(nil)
	base := "http://" + s.Listener.Addr().String()
	s.Config.Handler = api.Handler(b, base)
	s.Start()
	t.Cleanup(s.Close)
	ctx := context.Background()
	card, err := agentcard.DefaultResolver.Resolve(ctx, s.URL)
	if err != nil {
		t.Fatal(err)
	}
	if card.Name != "Agentiplex" || len(card.SupportedInterfaces) != 2 ||
		card.SupportedInterfaces[0].URL != s.URL+"/a2a" || card.SupportedInterfaces[0].ProtocolBinding != a2a.TransportProtocolJSONRPC ||
		card.SupportedInterfaces[1].URL != s.URL+"/a2a/rest" || card.SupportedInterfaces[1].ProtocolBinding != a2a.TransportProtocolHTTPJSON ||
		card.SupportedInterfaces[0].ProtocolVersion != a2a.Version || card.SupportedInterfaces[1].ProtocolVersion != a2a.Version ||
		!card.Capabilities.Streaming || card.Capabilities.PushNotifications {
		t.Fatalf("unexpected advertised card: %+v", card)
	}
	c, err := a2aclient.NewFromCard(ctx, card)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Destroy() })
	return s, c
}

func sendRequest(id, target, text string, immediate bool) *a2a.SendMessageRequest {
	msg := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewDataPart(map[string]any{
		"operation": "send", "target": target, "text": text,
	}))
	msg.ID = id
	return &a2a.SendMessageRequest{Message: msg, Config: &a2a.SendMessageConfig{ReturnImmediately: immediate}}
}

func nativeSend(t *testing.T, c *a2aclient.Client, req *a2a.SendMessageRequest) *a2a.Task {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	res, err := c.SendMessage(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	task, ok := res.(*a2a.Task)
	if !ok || task == nil || task.ID == "" || task.ContextID == "" {
		t.Fatalf("expected bus-owned A2A task, got %T %+v", res, res)
	}
	return task
}

func nativeTask(t *testing.T, c *a2aclient.Client, id a2a.TaskID) *a2a.Task {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	task, err := c.GetTask(ctx, &a2a.GetTaskRequest{ID: id})
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func waitNative(t *testing.T, c *a2aclient.Client, id a2a.TaskID, state a2a.TaskState) *a2a.Task {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		task := nativeTask(t, c, id)
		if task.Status.State == state {
			return task
		}
		if task.Status.State.Terminal() {
			t.Fatalf("unexpected terminal state %s", task.Status.State)
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("task %s did not reach %s", id, state)
	return nil
}

func TestA2AIngressOfflineRestartAndDeduplication(t *testing.T) {
	cfg := config(t)
	b := open(t, cfg)
	a := &agentService{}
	a.start(t, false)
	defer a.stop()
	ctx := context.Background()
	if _, err := b.Register(ctx, "architect", a.URL()); err != nil {
		t.Fatal(err)
	}
	s, c := ingressClient(t, b)
	a.stop()
	req := sendRequest("native-offline", "architect", "review requirement 42", true)
	task := nativeSend(t, c, req)
	if task.Status.State != a2a.TaskStateSubmitted {
		t.Fatalf("enqueue state: %s", task.Status.State)
	}
	duplicate := nativeSend(t, c, req)
	if task.ID != duplicate.ID || task.ContextID != duplicate.ContextID {
		t.Fatal("duplicate returned another task")
	}
	if _, err := c.SendMessage(ctx, sendRequest("native-offline", "architect", "different", true)); !errors.Is(err, a2a.ErrInvalidParams) {
		t.Fatalf("conflicting messageId: %v", err)
	}
	_ = c.Destroy()
	s.Close()
	b.Close()

	b2 := open(t, cfg)
	_, c2 := ingressClient(t, b2)
	pending := nativeTask(t, c2, task.ID)
	if pending.Status.State != a2a.TaskStateSubmitted || pending.ContextID != task.ContextID {
		t.Fatalf("task after restart: %+v", pending)
	}
	a.start(t, false)
	done := waitNative(t, c2, task.ID, a2a.TaskStateCompleted)
	if len(done.Artifacts) != 1 || done.Artifacts[0].Name != "downstream-response" {
		t.Fatalf("missing downstream artifact: %+v", done)
	}
	result, err := json.Marshal(done.Artifacts[0].Parts[0].Data())
	if err != nil || !strings.Contains(string(result), "SIMULATED architect") {
		t.Fatalf("downstream response: %s %v", result, err)
	}
	replay := nativeSend(t, c2, req)
	if replay.ID != task.ID || replay.Status.State != a2a.TaskStateCompleted || a.calls.Load() != 1 {
		t.Fatalf("retry replayed downstream work: %d", a.calls.Load())
	}
	zero := 0
	withoutHistory, err := c2.GetTask(ctx, &a2a.GetTaskRequest{ID: task.ID, HistoryLength: &zero})
	if err != nil || len(withoutHistory.History) != 0 {
		t.Fatalf("historyLength=0: %v", err)
	}
	if len(done.History) != 1 || done.History[0].ID != req.Message.ID {
		t.Fatal("original message identity missing")
	}
}

func TestA2AIngressBlockingAndErrors(t *testing.T) {
	b := open(t, config(t))
	a := &agentService{}
	a.start(t, false)
	defer a.stop()
	ctx := context.Background()
	if _, err := b.Register(ctx, "architect", a.URL()); err != nil {
		t.Fatal(err)
	}
	_, c := ingressClient(t, b)
	task := nativeSend(t, c, sendRequest("native-blocking", "architect", "blocking request", false))
	if task.Status.State != a2a.TaskStateCompleted || a.calls.Load() != 1 {
		t.Fatalf("blocking response: %+v, calls %d", task, a.calls.Load())
	}
	if _, err := c.GetTask(ctx, &a2a.GetTaskRequest{ID: "missing"}); !errors.Is(err, a2a.ErrTaskNotFound) {
		t.Fatalf("unknown task: %v", err)
	}
	cli, err := b.Send(ctx, "architect", "admin message", "cli-only")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.GetTask(ctx, &a2a.GetTaskRequest{ID: a2a.TaskID(cli.ID)}); !errors.Is(err, a2a.ErrTaskNotFound) {
		t.Fatalf("CLI record exposed as A2A task: %v", err)
	}
	if _, err := c.SendMessage(ctx, sendRequest("unknown", "missing", "text", true)); !errors.Is(err, a2a.ErrInvalidParams) {
		t.Fatalf("unknown target: %v", err)
	}
	invalid := &a2a.SendMessageRequest{Message: a2a.NewMessage(a2a.MessageRoleUser, a2a.NewDataPart(map[string]any{"text": "not a routing request"}))}
	if _, err := c.SendMessage(ctx, invalid); !errors.Is(err, a2a.ErrInvalidParams) {
		t.Fatalf("invalid input: %v", err)
	}
	if _, err := c.CancelTask(ctx, &a2a.CancelTaskRequest{ID: task.ID}); !errors.Is(err, a2a.ErrTaskNotCancelable) {
		t.Fatalf("unsupported cancellation: %v", err)
	}
}

func TestA2AIngressAmbiguousOutcome(t *testing.T) {
	b := open(t, config(t))
	a := &agentService{}
	a.start(t, true)
	defer a.stop()
	if _, err := b.Register(context.Background(), "architect", a.URL()); err != nil {
		t.Fatal(err)
	}
	_, c := ingressClient(t, b)
	req := sendRequest("native-uncertain", "architect", "side effect", false)
	task := nativeSend(t, c, req)
	meta, ok := task.Metadata["https://github.com/tbrandenburg/agentiplex"].(map[string]any)
	if task.Status.State != a2a.TaskStateFailed || !ok || meta["deliveryState"] != "uncertain" || a.calls.Load() != 1 {
		t.Fatalf("ambiguous result not distinguished: %+v", task)
	}
	if replay := nativeSend(t, c, req); replay.ID != task.ID || a.calls.Load() != 1 {
		t.Fatal("ambiguous work replayed")
	}
}

func TestA2AIngressAcceptedTaskSurvivesRestart(t *testing.T) {
	t.Run("direct", func(t *testing.T) { testAcceptedTaskSurvivesRestart(t, false) })
	t.Run("pool", func(t *testing.T) { testAcceptedTaskSurvivesRestart(t, true) })
}

func testAcceptedTaskSurvivesRestart(t *testing.T, pool bool) {
	cfg := config(t)
	cfg.MaxAttempts = 1 // previous accepted-task limit was six polls
	cfg.TaskPollInterval = time.Second
	cfg.HealthInterval = 0
	b := open(t, cfg)
	ctx := context.Background()

	// Independent SDK server creates a task and waits for an explicit release.
	// Its lifetime is independent of the Agentiplex daemon.
	var calls atomic.Int32
	var unavailable atomic.Bool
	releaseCh := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCh) }) }
	defer release()
	target := httptest.NewUnstartedServer(nil)
	base := "http://" + target.Listener.Addr().String()
	card := &a2a.AgentCard{
		Name: "Delayed tester", Description: "Independent task-producing test agent", Version: "0.1.0",
		SupportedInterfaces: []*a2a.AgentInterface{a2a.NewAgentInterface(base+"/invoke", a2a.TransportProtocolJSONRPC)},
		DefaultInputModes:   []string{"text/plain"}, DefaultOutputModes: []string{"text/plain"},
		Skills: []a2a.AgentSkill{{ID: "testing", Name: "Testing", Description: "Delayed verification", Tags: []string{"testing"}}},
	}
	executor := a2asrv.AgentExecutorFunc(func(ctx context.Context, ec *a2asrv.ExecutorContext) iter.Seq2[a2a.Event, error] {
		return func(yield func(a2a.Event, error) bool) {
			calls.Add(1)
			if !yield(&a2a.Task{ID: ec.TaskID, ContextID: ec.ContextID, Status: a2a.TaskStatus{State: a2a.TaskStateWorking}}, nil) {
				return
			}
			select {
			case <-releaseCh:
			case <-ctx.Done():
				return
			}
			if !yield(a2a.NewArtifactEvent(ec, a2a.NewTextPart("verified")), nil) {
				return
			}
			yield(a2a.NewStatusUpdateEvent(ec, a2a.TaskStateCompleted, nil), nil)
		}
	})
	mux := http.NewServeMux()
	mux.Handle("/invoke", a2asrv.NewJSONRPCHandler(a2asrv.NewHandler(executor)))
	mux.Handle(a2asrv.WellKnownAgentCardPath, a2asrv.NewStaticAgentCardHandler(card))
	target.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if unavailable.Load() && r.URL.Path == "/invoke" {
			http.Error(w, "temporary outage", 503)
			return
		}
		mux.ServeHTTP(w, r)
	})
	target.Start()
	t.Cleanup(func() { release(); target.Close() })

	if _, err := b.Register(ctx, "tester", target.URL); err != nil {
		t.Fatal(err)
	}
	var alternate *agentService
	if pool {
		alternate = &agentService{}
		alternate.start(t, false)
		t.Cleanup(alternate.stop)
		if _, err := b.Register(ctx, "tester-z", alternate.URL()); err != nil {
			t.Fatal(err)
		}
		if _, err := b.SetCollection(ctx, "pool", "testers", []string{"tester", "tester-z"}); err != nil {
			t.Fatal(err)
		}
	}
	s, c := ingressClient(t, b)
	req := sendRequest("native-active", "tester", "verify requirement", true)
	if pool {
		req.Message.Parts = a2a.ContentParts{a2a.NewDataPart(map[string]any{"operation": "dispatch", "target": "testers", "text": "verify requirement"})}
	}
	task := nativeSend(t, c, req)
	accepted := wait(t, b, string(task.ID), "accepted")
	if accepted.TaskID == "" || accepted.TaskID == string(task.ID) || calls.Load() != 1 {
		t.Fatalf("invalid downstream correlation: %+v, calls %d", accepted, calls.Load())
	}
	if pool && accepted.AssignedAgent != "tester" {
		t.Fatalf("wrong initial assignment: %+v", accepted)
	}
	health, err := b.AgentHealth("tester")
	if err != nil || !health.Busy {
		t.Fatalf("active endpoint not marked busy: %+v %v", health, err)
	}
	working := nativeTask(t, c, task.ID)
	if working.Status.State != a2a.TaskStateWorking {
		t.Fatalf("accepted task not working: %s", working.Status.State)
	}
	if pool {
		// While the first downstream task is working, the second eligible
		// member must receive a distinct dispatch without waiting for release.
		next, err := b.Dispatch(ctx, "testers", "concurrent verification", "pool-active-other")
		if err != nil {
			t.Fatal(err)
		}
		done := wait(t, b, next.ID, "completed")
		if done.AssignedAgent != "tester-z" || alternate.calls.Load() != 1 || calls.Load() != 1 {
			t.Fatalf("busy member was reused or available member blocked: %+v", done)
		}
	}
	// Observe healthy active work beyond the former total-poll budget.
	waitFor := func(bus *core.Bus, predicate func(core.Delivery) bool) core.Delivery {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			d, err := bus.Delivery(string(task.ID))
			if err != nil || d.State != "accepted" {
				t.Fatalf("lost accepted task: %+v %v", d, err)
			}
			if predicate(d) {
				return d
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("monitoring condition not met")
		return core.Delivery{}
	}
	healthy := waitFor(b, func(d core.Delivery) bool {
		return d.Polls > cfg.MaxAttempts*6 && d.PollFailures == 0 && d.LastObservedAt != nil
	})
	unavailable.Store(true)
	lost := waitFor(b, func(d core.Delivery) bool { return d.PollFailures >= 2 })
	if lost.TaskID != accepted.TaskID || lost.LastObservedAt == nil || lost.LastObservedAt.Before(*healthy.LastObservedAt) || calls.Load() != 1 {
		t.Fatalf("outage lost last valid observation or replayed task: %+v", lost)
	}
	// Daemon restart during an outage must not reset the known handle or
	// release the busy endpoint. Re-observation resets consecutive failures.
	_ = c.Destroy()
	s.Close()
	b.Close()

	b2 := open(t, cfg)
	_, c2 := ingressClient(t, b2)
	retained, err := b2.Delivery(string(task.ID))
	if err != nil || retained.TaskID != accepted.TaskID || retained.PollFailures < 2 || retained.Polls < lost.Polls {
		t.Fatalf("monitoring state lost: %+v %v", retained, err)
	}
	health, err = b2.AgentHealth("tester")
	if err != nil || !health.Busy {
		t.Fatalf("unobservable task released endpoint: %+v %v", health, err)
	}
	unavailable.Store(false)
	waitFor(b2, func(d core.Delivery) bool {
		return d.PollFailures == 0 && d.Polls > retained.Polls && d.LastObservedAt != nil && d.LastObservedAt.After(*lost.LastObservedAt)
	})
	if working = nativeTask(t, c2, task.ID); working.Status.State != a2a.TaskStateWorking {
		t.Fatalf("active task lost after restart: %s", working.Status.State)
	}
	release()
	done := waitNative(t, c2, task.ID, a2a.TaskStateCompleted)
	d, err := b2.Delivery(string(task.ID))
	if err != nil || d.TaskID != accepted.TaskID || d.ContextID != accepted.ContextID || calls.Load() != 1 {
		t.Fatalf("downstream task was not recovered: %+v %v; calls %d", d, err, calls.Load())
	}
	if pool && (d.AssignedAgent != "tester" || alternate.calls.Load() != 1) {
		t.Fatalf("accepted pool task reassigned: %+v", d)
	}
	health, err = b2.AgentHealth("tester")
	if err != nil || health.Busy {
		t.Fatalf("completed endpoint still busy: %+v %v", health, err)
	}
	raw, err := json.Marshal(done.Artifacts)
	if err != nil || !strings.Contains(string(raw), "verified") {
		t.Fatalf("downstream artifact missing: %s %v", raw, err)
	}
}

func TestA2ADurableInputContinuation(t *testing.T) {
	cfg := config(t)
	cfg.TaskPollInterval = time.Second
	cfg.HealthInterval = 0
	b := open(t, cfg)
	ctx := context.Background()
	var calls atomic.Int32
	var wrongTask atomic.Bool
	var originalTask a2a.TaskID
	var originalContext string
	var mu sync.Mutex
	target := httptest.NewUnstartedServer(nil)
	base := "http://" + target.Listener.Addr().String()
	card := &a2a.AgentCard{
		Name: "Approval tester", Description: "Independent interruptible agent", Version: "0.1.0",
		SupportedInterfaces: []*a2a.AgentInterface{a2a.NewAgentInterface(base+"/invoke", a2a.TransportProtocolJSONRPC)},
		DefaultInputModes:   []string{"text/plain"}, DefaultOutputModes: []string{"text/plain"},
		Skills: []a2a.AgentSkill{{ID: "testing", Name: "Testing", Description: "Approval", Tags: []string{"testing"}}},
	}
	executor := a2asrv.AgentExecutorFunc(func(ctx context.Context, ec *a2asrv.ExecutorContext) iter.Seq2[a2a.Event, error] {
		return func(yield func(a2a.Event, error) bool) {
			n := calls.Add(1)
			mu.Lock()
			if n == 1 {
				originalTask = ec.TaskID
				originalContext = ec.ContextID
			} else if originalTask != ec.TaskID || originalContext != ec.ContextID {
				wrongTask.Store(true)
			}
			mu.Unlock()
			if n == 1 {
				if !yield(&a2a.Task{ID: ec.TaskID, ContextID: ec.ContextID, Status: a2a.TaskStatus{State: a2a.TaskStateWorking}}, nil) {
					return
				}
				msg := a2a.NewMessage(a2a.MessageRoleAgent, a2a.NewTextPart("Approve reviewed change?"))
				yield(a2a.NewStatusUpdateEvent(ec, a2a.TaskStateInputRequired, msg), nil)
				return
			}
			yield(a2a.NewStatusUpdateEvent(ec, a2a.TaskStateCompleted, nil), nil)
		}
	})
	mux := http.NewServeMux()
	mux.Handle("/invoke", a2asrv.NewJSONRPCHandler(a2asrv.NewHandler(executor)))
	mux.Handle(a2asrv.WellKnownAgentCardPath, a2asrv.NewStaticAgentCardHandler(card))
	target.Config.Handler = mux
	target.Start()
	t.Cleanup(target.Close)
	if _, err := b.Register(ctx, "approver", target.URL); err != nil {
		t.Fatal(err)
	}
	s, c := ingressClient(t, b)
	task := nativeSend(t, c, sendRequest("approval-start", "approver", "prepare change", true))
	suspended := waitNative(t, c, task.ID, a2a.TaskStateInputRequired)
	if suspended.Status.Message == nil || len(suspended.Status.Message.Parts) == 0 || suspended.Status.Message.Parts[0].Text() != "Approve reviewed change?" {
		t.Fatalf("missing approval prompt: %+v", suspended.Status)
	}
	d, err := b.Delivery(string(task.ID))
	if err != nil || d.State != "suspended" {
		t.Fatalf("suspension: %+v %v", d, err)
	}
	if h, err := b.AgentHealth("approver"); err != nil || !h.Busy {
		t.Fatalf("reservation: %+v %v", h, err)
	}
	other := &agentService{}
	other.start(t, false)
	t.Cleanup(other.stop)
	if _, err := b.Register(ctx, "other", other.URL()); err != nil {
		t.Fatal(err)
	}
	work, err := b.Send(ctx, "other", "unrelated work", "unrelated-work")
	if err != nil {
		t.Fatal(err)
	}
	wait(t, b, work.ID, "completed")
	_ = c.Destroy()
	s.Close()
	b.Close()
	b2 := open(t, cfg)
	_, c2 := ingressClient(t, b2)
	recovered := nativeTask(t, c2, task.ID)
	if recovered.ContextID != task.ContextID || recovered.Status.State != a2a.TaskStateInputRequired || calls.Load() != 1 {
		t.Fatalf("lost suspension: %+v calls=%d", recovered, calls.Load())
	}
	reply := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart("Approve"))
	reply.ID = "approval-reply"
	reply.TaskID = task.ID
	reply.ContextID = task.ContextID
	req := &a2a.SendMessageRequest{Message: reply, Config: &a2a.SendMessageConfig{ReturnImmediately: true}}
	// A read-only poll can temporarily own the record. Retry the same ID.
	deadline := time.Now().Add(10 * time.Second)
	for {
		result, err := c2.SendMessage(ctx, req)
		if err == nil {
			if got, ok := result.(*a2a.Task); !ok || got.ID != task.ID {
				t.Fatalf("reply returned %v", result)
			}
			break
		}
		if !errors.Is(err, a2a.ErrServerError) || time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(25 * time.Millisecond)
	}
	waitNative(t, c2, task.ID, a2a.TaskStateCompleted)
	duplicate := nativeSend(t, c2, req)
	if duplicate.ID != task.ID || duplicate.Status.State != a2a.TaskStateCompleted || calls.Load() != 2 || wrongTask.Load() {
		t.Fatalf("continuation replay or changed downstream task: %+v calls=%d", duplicate, calls.Load())
	}
	conflicting := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart("Reject"))
	conflicting.ID = reply.ID
	conflicting.TaskID = task.ID
	conflicting.ContextID = task.ContextID
	if _, err := c2.SendMessage(ctx, &a2a.SendMessageRequest{Message: conflicting, Config: &a2a.SendMessageConfig{ReturnImmediately: true}}); !errors.Is(err, a2a.ErrInvalidParams) {
		t.Fatalf("conflicting duplicate: %v", err)
	}
}
