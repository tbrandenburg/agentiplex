package core

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/tbrandenburg/agentiplex/internal/simagent"
)

func TestObjectiveTargetUsesCapacityAwarePoolSelection(t *testing.T) {
	ctx := context.Background()
	b := retentionBus(t)
	for _, id := range []string{"alpha", "beta"} {
		srv := httptest.NewServer(nil)
		srv.Config.Handler = simagent.Handler(srv.URL, id, "planning", func() {})
		t.Cleanup(srv.Close)
		if _, err := b.Register(ctx, id, srv.URL); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.SetCollection(ctx, "pool", "team", []string{"alpha", "beta"}); err != nil {
		t.Fatal(err)
	}
	alpha, err := b.Agent("alpha")
	if err != nil {
		t.Fatal(err)
	}
	held := Delivery{ID: "held", Target: "alpha", Text: "work", State: "accepted", UpdatedAt: time.Now().UTC()}
	held.bind(alpha.binding())
	putDelivery(t, b, held)

	target, assigned, err := b.objectiveTarget(ctx)
	if err != nil || target != "beta" || assigned != "beta" {
		t.Fatalf("busy first member: %q %q %v", target, assigned, err)
	}
	b.mu.Lock()
	cursor := b.poolCursor["team"]
	b.mu.Unlock()
	if cursor != 0 {
		t.Fatalf("cursor should rotate past beta, got %d", cursor)
	}

	beta, _ := b.Agent("beta")
	busy := Delivery{ID: "held2", Target: "beta", Text: "work", State: "accepted", UpdatedAt: time.Now().UTC()}
	busy.bind(beta.binding())
	putDelivery(t, b, busy)
	if _, _, err = b.objectiveTarget(ctx); !errors.Is(err, ErrConflict) {
		t.Fatalf("all busy must conflict: %v", err)
	}
}

func TestObjectiveTargetRotatesAndRejectsAmbiguity(t *testing.T) {
	ctx := context.Background()
	b := retentionBus(t)
	for _, id := range []string{"alpha", "beta"} {
		srv := httptest.NewServer(nil)
		srv.Config.Handler = simagent.Handler(srv.URL, id, "planning", func() {})
		t.Cleanup(srv.Close)
		if _, err := b.Register(ctx, id, srv.URL); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := b.objectiveTarget(ctx); !errors.Is(err, ErrNoObjectiveRoute) {
		t.Fatalf("two agents, no pool: %v", err)
	}
	if _, err := b.SetCollection(ctx, "pool", "p1", []string{"alpha", "beta"}); err != nil {
		t.Fatal(err)
	}
	var got []string
	for range 3 {
		target, _, err := b.objectiveTarget(ctx)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, target)
	}
	if got[0] != "alpha" || got[1] != "beta" || got[2] != "alpha" {
		t.Fatalf("rotation: %v", got)
	}
	if _, err := b.SetCollection(ctx, "pool", "p2", []string{"alpha"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.objectiveTarget(ctx); !errors.Is(err, ErrNoObjectiveRoute) {
		t.Fatalf("two pools: %v", err)
	}
}
