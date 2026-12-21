package core

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/tbrandenburg/agentiplex/internal/adapters/execution"
	"github.com/tbrandenburg/agentiplex/internal/security"
)

func suspendedFixture(t *testing.T, caller string) Delivery {
	t.Helper()
	msg := a2a.NewMessage(a2a.MessageRoleAgent, a2a.NewTextPart("Approve revision A?"))
	msg.ID = "interruption-a"
	task := a2a.Task{ID: "remote-task", ContextID: "remote-context", Status: a2a.TaskStatus{State: a2a.TaskStateInputRequired, Message: msg}}
	raw, err := json.Marshal(task)
	if err != nil {
		t.Fatal(err)
	}
	return Delivery{
		ID: scopedID(ingressPrefix, caller, "initial"), IngressMessageID: "initial",
		Caller: caller, Target: "specialist", Protocol: "a2a", Endpoint: "http://example.test/a2a",
		Capacity: "http://example.test/a2a", State: "suspended", TaskID: string(task.ID),
		ContextID: task.ContextID, Result: raw, UpdatedAt: time.Now().UTC(),
	}
}

func continuationRequest(d Delivery, id, text string) *a2a.SendMessageRequest {
	msg := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart(text))
	msg.ID = id
	msg.TaskID = a2a.TaskID(d.ID)
	msg.ContextID = "ctx-" + d.ID
	return &a2a.SendMessageRequest{Message: msg, Config: &a2a.SendMessageConfig{ReturnImmediately: true}}
}

func TestContinuationOwnershipAndSingleAdmission(t *testing.T) {
	b := retentionBus(t)
	ctx := context.Background()
	owner := security.WithPrincipal(ctx, security.Principal{Role: security.RoleAgent, AgentID: "alpha"})
	other := security.WithPrincipal(ctx, security.Principal{Role: security.RoleAgent, AgentID: "beta"})
	d := suspendedFixture(t, "alpha")
	putDelivery(t, b, d)
	if _, err := b.sweepRetention(ctx, time.Now().Add(10*24*time.Hour), 7*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SendMessage(other, continuationRequest(d, "reply-a", "Approve")); !errors.Is(err, a2a.ErrTaskNotFound) {
		t.Fatalf("foreign reply: %v", err)
	}
	bad := continuationRequest(d, "reply-b", "Approve")
	bad.Message.ContextID = "wrong-context"
	if _, err := b.SendMessage(owner, bad); !errors.Is(err, a2a.ErrInvalidParams) {
		t.Fatalf("wrong context: %v", err)
	}
	var wg sync.WaitGroup
	var successes atomic.Int32
	for _, id := range []string{"reply-a", "reply-b"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := b.SendMessage(owner, continuationRequest(d, id, "Approve")); err == nil {
				successes.Add(1)
			} else if !errors.Is(err, a2a.ErrInvalidParams) {
				t.Errorf("concurrent reply: %v", err)
			}
		}()
	}
	wg.Wait()
	got, err := b.Delivery(d.ID)
	if err != nil || successes.Load() != 1 || got.PendingReply == nil || len(got.ReplyIDs) != 1 {
		t.Fatalf("expected one admission: %+v %v successes=%d", got, err, successes.Load())
	}
	var winner string
	for _, id := range []string{"reply-a", "reply-b"} {
		if scopedID("reply-", d.ID, id) == got.PendingReply.ID {
			winner = id
		}
	}
	if winner == "" {
		t.Fatal("missing winner")
	}
	if _, err := b.SendMessage(owner, continuationRequest(d, winner, "Approve")); err != nil {
		t.Fatalf("duplicate: %v", err)
	}
	if _, err := b.SendMessage(owner, continuationRequest(d, winner, "Reject")); !errors.Is(err, a2a.ErrInvalidParams) {
		t.Fatalf("conflicting duplicate: %v", err)
	}
}

type continuationTestAdapter struct {
	bindingTestAdapter
	snapshot  execution.Result
	resumes   atomic.Int32
	incorrect atomic.Bool
	fail      bool
}

func (a *continuationTestAdapter) Observe(_ context.Context, ref execution.Ref) (*execution.Result, error) {
	r := a.snapshot
	return &r, nil
}
func (a *continuationTestAdapter) Submit(_ context.Context, req execution.Request) (*execution.Result, error) {
	a.resumes.Add(1)
	if req.TaskID != "remote-task" || req.ContextID != "remote-context" || req.Text != "Approve" || req.ID == "" {
		a.incorrect.Store(true)
	}
	if a.fail {
		return nil, errors.New("response lost after send")
	}
	return &execution.Result{ID: req.TaskID, ContextID: req.ContextID, State: "completed", Observed: true}, nil
}

// Inject persisted boundaries with workers stopped. A queued reply is safe to
// send after restart; an attempting reply is ambiguous even if the process
// happened to die immediately before transmission.
func TestContinuationRestartBoundaries(t *testing.T) {
	for _, scenario := range []string{"queued", "attempting", "lost-response", "changed-interruption"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			cfg := DefaultConfig()
			cfg.Storage = t.TempDir()
			cfg.HealthInterval = 0
			cfg.TaskPollInterval = time.Second
			cfg.RetryDelay = time.Second
			d := suspendedFixture(t, "")
			adapter := &continuationTestAdapter{snapshot: execution.Result{ID: d.TaskID, ContextID: d.ContextID, State: "input-required", Native: d.Result, Observed: true}, fail: scenario == "lost-response"}
			if scenario == "changed-interruption" {
				var remote a2a.Task
				if err := json.Unmarshal(d.Result, &remote); err != nil {
					t.Fatal(err)
				}
				remote.Status.Message.ID = "interruption-b"
				raw, err := json.Marshal(remote)
				if err != nil {
					t.Fatal(err)
				}
				adapter.snapshot.Native = raw
			}
			adapters := map[string]execution.Adapter{"a2a": adapter}
			b, err := openWithAdapters(ctx, cfg, adapters)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			b.cancel()
			b.wg.Wait()
			putDelivery(t, b, d)
			req := continuationRequest(d, "resume", "Approve")
			if _, err = b.SendMessage(ctx, req); err != nil {
				t.Fatal(err)
			}
			if scenario == "attempting" {
				queued, err := b.rawDelivery(d.ID)
				if err != nil {
					t.Fatal(err)
				}
				if err = b.save(&queued, "attempting", "injected crash boundary"); err != nil {
					t.Fatal(err)
				}
			}
			if _, err = b.store.JS.Publish(b.store.WorkPrefix+d.Target, []byte(d.ID)); err != nil {
				t.Fatal(err)
			}
			b.Close()
			b2, err := openWithAdapters(ctx, cfg, adapters)
			if err != nil {
				t.Fatal(err)
			}
			defer b2.Close()
			wantState, wantCalls := "completed", int32(1)
			switch scenario {
			case "attempting":
				wantState, wantCalls = "uncertain", 0
			case "lost-response":
				wantState = "uncertain"
			case "changed-interruption":
				wantState, wantCalls = "suspended", 0
			}
			var got Delivery
			deadline := time.Now().Add(15 * time.Second)
			for time.Now().Before(deadline) {
				got, err = b2.Delivery(d.ID)
				if err != nil {
					t.Fatal(err)
				}
				if got.State == wantState && (scenario != "changed-interruption" || got.PendingReply == nil) {
					break
				}
				time.Sleep(25 * time.Millisecond)
			}
			if got.State != wantState || (scenario == "changed-interruption" && got.PendingReply != nil) || adapter.resumes.Load() != wantCalls || adapter.incorrect.Load() || got.TaskID != d.TaskID || got.ContextID != d.ContextID {
				t.Fatalf("recovery: %+v calls=%d want %s/%d", got, adapter.resumes.Load(), wantState, wantCalls)
			}
			if _, err = b2.SendMessage(ctx, req); err != nil {
				t.Fatalf("duplicate after recovery: %v", err)
			}
			if adapter.resumes.Load() != wantCalls {
				t.Fatal("duplicate sent another continuation")
			}
		})
	}
}
