package core

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tbrandenburg/agentiplex/internal/adapters/execution"
)

// A test adapter models a session/host turn without using an A2A card or
// network endpoint. It deliberately exposes two addresses for one capacity.
type bindingTestAdapter struct {
	submits   atomic.Int32
	blockLead atomic.Bool
}

func (a *bindingTestAdapter) ResolveAgent(_ context.Context, address string) (execution.AgentInfo, error) {
	return execution.AgentInfo{
		Address: address, Target: address,
		Metadata: execution.Metadata{Name: address, Description: "test agent", Skills: []execution.Skill{{ID: "review", Name: "Review", Tags: []string{"test"}}}},
	}, nil
}

func (a *bindingTestAdapter) CapacityKey(target string) string {
	return strings.TrimSuffix(target, "-alias")
}

func (a *bindingTestAdapter) Submit(_ context.Context, req execution.Request) (*execution.Result, error) {
	a.submits.Add(1)
	return &execution.Result{ID: req.ID, ContextID: a.CapacityKey(req.Target), State: "accepted", Observed: true}, nil
}

func (a *bindingTestAdapter) Observe(_ context.Context, ref execution.Ref) (*execution.Result, error) {
	state := "completed"
	if a.CapacityKey(ref.Target) == "runtime/lead" && a.blockLead.Load() {
		state = "accepted"
	}
	return &execution.Result{ID: ref.ID, ContextID: a.CapacityKey(ref.Target), State: state, Observed: true, Native: json.RawMessage(`{"turn":"observed"}`)}, nil
}

func waitBindingState(t *testing.T, b *Bus, id, state string) Delivery {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		d, err := b.Delivery(id)
		if err != nil {
			t.Fatal(err)
		}
		if d.State == state {
			return d
		}
		if terminalState(d.State) {
			t.Fatalf("delivery settled before %s: %+v", state, d)
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("delivery %s did not reach %s", id, state)
	return Delivery{}
}

func TestProtocolBindingRecoveryAndCapacity(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Storage = t.TempDir()
	cfg.HealthInterval = 0
	cfg.RetryDelay = time.Second
	cfg.TaskPollInterval = time.Second
	ctx := context.Background()
	local, host := &bindingTestAdapter{}, &bindingTestAdapter{}
	local.blockLead.Store(true)
	adapters := map[string]execution.Adapter{"acp": local, "ahp": host}
	b, err := openWithAdapters(ctx, cfg, adapters)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	for _, agent := range []struct{ id, protocol, address string }{
		{"lead", "acp", "runtime/lead"},
		{"alias", "acp", "runtime/lead-alias"},
		{"expert", "acp", "runtime/expert"},
		{"critic", "ahp", "runtime/lead"},
	} {
		a, err := b.register(ctx, agent.id, agent.protocol, agent.address)
		if err != nil || len(a.Card) != 0 || a.Metadata == nil || a.Protocol != agent.protocol {
			t.Fatalf("registration: %+v %v", a, err)
		}
	}
	if _, err := b.register(ctx, "unknown", "unknown", "runtime/lead"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown adapter accepted: %v", err)
	}
	if found, err := b.Discover("review", "test", ""); err != nil || len(found) != 4 {
		t.Fatalf("discovery: %+v %v", found, err)
	}

	lead, err := b.Send(ctx, "lead", "first", "first")
	if err != nil {
		t.Fatal(err)
	}
	accepted := waitBindingState(t, b, lead.ID, "accepted")
	if accepted.TaskID != lead.ID || accepted.Protocol != "acp" || accepted.Capacity != "runtime/lead" {
		t.Fatalf("binding lost: %+v", accepted)
	}
	alias, err := b.Send(ctx, "alias", "second", "second")
	if err != nil {
		t.Fatal(err)
	}
	expert, err := b.Send(ctx, "expert", "third", "third")
	if err != nil {
		t.Fatal(err)
	}
	critic, err := b.Send(ctx, "critic", "fourth", "fourth")
	if err != nil {
		t.Fatal(err)
	}
	waitBindingState(t, b, expert.ID, "completed")
	waitBindingState(t, b, critic.ID, "completed")
	if d, err := b.Delivery(alias.ID); err != nil || d.State != "queued" || local.submits.Load() != 2 || host.submits.Load() != 1 {
		t.Fatalf("alias not serialized: %+v %v, counts %d/%d", d, err, local.submits.Load(), host.submits.Load())
	}
	if h, err := b.AgentHealth("alias"); err != nil || !h.Busy {
		t.Fatalf("alias health: %+v %v", h, err)
	}
	b.Close()

	recovered, err := openWithAdapters(ctx, cfg, adapters)
	if err != nil {
		t.Fatal(err)
	}
	defer recovered.Close()
	if d, err := recovered.Delivery(lead.ID); err != nil || d.State != "accepted" || d.TaskID != accepted.TaskID || d.binding() != accepted.binding() {
		t.Fatalf("accepted binding lost across restart: %+v %v", d, err)
	}
	if h, err := recovered.AgentHealth("alias"); err != nil || !h.Busy {
		t.Fatalf("reservation lost across restart: %+v %v", h, err)
	}
	local.blockLead.Store(false)
	waitBindingState(t, recovered, lead.ID, "completed")
	waitBindingState(t, recovered, alias.ID, "completed")
	if local.submits.Load() != 3 || host.submits.Load() != 1 {
		t.Fatalf("execution replay: %d/%d", local.submits.Load(), host.submits.Load())
	}
}

func TestLegacyA2ABinding(t *testing.T) {
	var a Agent
	if err := json.Unmarshal([]byte(`{"id":"old","cardUrl":"http://example.test/card","endpoint":"http://example.test/a2a","card":{"name":"Old","description":"old card","skills":[{"id":"review","name":"Review","tags":["test"]}]}}`), &a); err != nil {
		t.Fatal(err)
	}
	if err := a.loadMetadata(); err != nil || a.Metadata.Name != "Old" || len(a.Metadata.Skills) != 1 {
		t.Fatalf("old card projection: %+v %v", a, err)
	}
	var d Delivery
	if err := json.Unmarshal([]byte(`{"endpoint":"http://example.test/a2a","cardUrl":"http://example.test/card","taskId":"old-task","state":"accepted"}`), &d); err != nil {
		t.Fatal(err)
	}
	if !a.binding().same(d.binding()) || d.TaskID != "old-task" || d.binding().protocol != "a2a" {
		t.Fatalf("legacy record mismatch: %+v %+v", a, d)
	}
	newBinding := binding{"a2a", a.CardURL, a.Endpoint, a.Endpoint}
	if !a.binding().same(newBinding) {
		t.Fatal("old and new reservations differ")
	}
}
