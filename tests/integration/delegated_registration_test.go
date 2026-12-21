package integration_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/tbrandenburg/agentiplex/core"
	"github.com/tbrandenburg/agentiplex/internal/security"
)

func TestDelegatedRegistration(t *testing.T) {
	ctx := context.Background()
	service := &agentService{}
	service.start(t, false)
	defer service.stop()
	untrusted := &agentService{}
	untrusted.start(t, false)
	defer untrusted.stop()
	cfg := config(t)
	cfg.HealthInterval = 0
	cfg.AllowedOrigins = []string{service.URL()}
	reg := core.Registry{Agents: map[string]core.AgentSpec{
		"alpha": {URL: service.URL(), Registration: core.RegistrationSpec{MaxAgents: 2}},
		"beta":  {URL: service.URL()},
	}}
	openConfigured := func() *core.Bus {
		b, err := core.OpenConfigured(ctx, cfg, reg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(b.Close)
		return b
	}
	b := openConfigured()
	env := identityServer(t, b, map[string]string{"alpha": alphaTok, "beta": betaTok}, opTok, viTok)
	alpha, beta := env.mcp(alphaTok), env.mcp(betaTok)
	args := map[string]any{"id": "specialist", "url": service.URL()}
	mcpCall(t, beta, "register_agent", args, true)
	mcpCall(t, alpha, "register_agent", map[string]any{"id": "unsafe", "url": untrusted.URL()}, true)
	mcpCall(t, alpha, "register_agent", map[string]any{"id": "beta", "url": service.URL()}, true)
	a := decodeMCP[core.Agent](t, mcpCall(t, alpha, "register_agent", args, false))
	if a.RegisteredBy != "alpha" {
		t.Fatalf("ownership: %+v", a)
	}
	mcpCall(t, alpha, "register_agent", args, false)
	mcpCall(t, beta, "unregister_agent", map[string]any{"id": "specialist"}, true)
	mcpCall(t, alpha, "unregister_agent", map[string]any{"id": "beta"}, true)
	d := decodeMCP[core.Delivery](t, mcpCall(t, alpha, "send_message", map[string]any{"target": "specialist", "text": "review", "idempotencyKey": "recruit-review"}, false))
	wait(t, b, d.ID, "completed")

	// One slot remains. Concurrent registrations share the admission lock.
	owner := security.WithPrincipal(ctx, security.Principal{Role: security.RoleAgent, AgentID: "alpha"})
	results := make(chan error, 6)
	for i := 0; i < cap(results); i++ {
		go func(i int) {
			_, err := b.RegisterAgent(owner, fmt.Sprintf("candidate-%d", i), service.URL())
			results <- err
		}(i)
	}
	success := 0
	for i := 0; i < cap(results); i++ {
		err := <-results
		if err == nil {
			success++
		} else if !errors.Is(err, core.ErrRegistrationLimit) {
			t.Fatal(err)
		}
	}
	if success != 1 {
		t.Fatalf("expected one remaining slot, got %d", success)
	}
	mcpCall(t, alpha, "register_agent", args, false)
	mcpCall(t, alpha, "register_agent", map[string]any{"id": "overflow", "url": service.URL()}, true)

	// Membership prevents removal; terminal delivery history does not.
	if _, err := b.SetCollection(ctx, "group", "team", []string{"specialist"}); err != nil {
		t.Fatal(err)
	}
	mcpCall(t, alpha, "unregister_agent", map[string]any{"id": "specialist"}, true)
	if _, err := b.SetCollection(ctx, "group", "team", []string{"beta"}); err != nil {
		t.Fatal(err)
	}
	env.s.Close()
	b.Close()
	b = openConfigured()
	env = identityServer(t, b, map[string]string{"alpha": alphaTok, "beta": betaTok}, opTok, viTok)
	alpha = env.mcp(alphaTok)
	mcpCall(t, alpha, "register_agent", map[string]any{"id": "overflow", "url": service.URL()}, true)
	mcpCall(t, alpha, "unregister_agent", map[string]any{"id": "specialist"}, false)
	if _, err := b.Agent("specialist"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("removed agent: %v", err)
	}
	if _, err := b.Delivery(d.ID); err != nil {
		t.Fatal(err)
	}
	mcpCall(t, alpha, "register_agent", map[string]any{"id": "replacement", "url": service.URL()}, false)
	events, err := b.Events(0)
	if err != nil {
		t.Fatal(err)
	}
	registered, removed := false, false
	for _, event := range events {
		if event.ID == "specialist" && event.Caller == "alpha" {
			registered = registered || event.Kind == "agent.registered"
			removed = removed || event.Kind == "agent.removed"
		}
	}
	if !registered || !removed {
		t.Fatal("missing attributed registry events")
	}

	// Offline queued work must prevent removing its recipient.
	service.stop()
	pending, err := b.Send(owner, "replacement", "pending review", "pending-review")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.UnregisterAgent(owner, "replacement"); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("removed pending recipient %s: %v", pending.ID, err)
	}
}
