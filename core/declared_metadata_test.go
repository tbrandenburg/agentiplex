package core

import (
	"context"
	"strings"
	"testing"

	"github.com/tbrandenburg/agentiplex/internal/adapters/execution"
)

func TestDeclaredMetadataValidation(t *testing.T) {
	const head = "registry:\n  runtimes: {}\n  agents:\n"
	for name, raw := range map[string]string{
		"a2a override description": "registry:\n  agents:\n    pm: {url: 'https://a.example', description: x}\n",
		"a2a override skills":      "registry:\n  agents:\n    pm: {url: 'https://a.example', skills: [{id: s}]}\n",
		"empty skill id":           head + "    r: {ahp_host: 'ws://127.0.0.1:1/ahp', ahp_chat: 'ahp-chat:/c', skills: [{id: ''}]}\n",
		"duplicate skill":          head + "    r: {ahp_host: 'ws://127.0.0.1:1/ahp', ahp_chat: 'ahp-chat:/c', skills: [{id: a}, {id: A}]}\n",
		"empty tag":                head + "    r: {ahp_host: 'ws://127.0.0.1:1/ahp', ahp_chat: 'ahp-chat:/c', skills: [{id: a, tags: [' ']}]}\n",
		"duplicate tag":            head + "    r: {ahp_host: 'ws://127.0.0.1:1/ahp', ahp_chat: 'ahp-chat:/c', skills: [{id: a, tags: [x, X]}]}\n",
		"unknown skill field":      head + "    r: {ahp_host: 'ws://127.0.0.1:1/ahp', ahp_chat: 'ahp-chat:/c', skills: [{id: a, role: x}]}\n",
	} {
		if _, err := ParseRegistry([]byte(raw)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	good := "registry:\n  agents:\n    r: {ahp_host: 'ws://127.0.0.1:1/ahp', ahp_chat: 'ahp-chat:/c', description: d, skills: [{id: a, name: A, tags: [x]}]}\n"
	r, err := ParseRegistry([]byte(good))
	if err != nil || r.Agents["r"].declared() == nil || r.Agents["r"].Skills[0].Tags[0] != "x" {
		t.Fatalf("good declaration: %+v %v", r, err)
	}
	if _, err := ParseRegistry([]byte(strings.Replace(good, ", description: d, skills: [{id: a, name: A, tags: [x]}]", "", 1))); err != nil {
		t.Fatalf("old declaration: %v", err)
	}
}

func TestDeclaredMetadataEditsRefreshRestart(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Storage = t.TempDir()
	cfg.HealthInterval = 0
	ctx := context.Background()
	ad := &bindingTestAdapter{}
	adapters := map[string]execution.Adapter{"ahp": ad}
	b, err := openWithAdapters(ctx, cfg, adapters)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	before, err := b.register(ctx, "critic", "ahp", "runtime/critic")
	if err != nil {
		t.Fatal(err)
	}
	if f, _ := b.Discover("", "declared", ""); len(f) != 0 {
		t.Fatalf("tag matched before declaration: %+v", f)
	}
	decl := &Declared{Description: "custom", Skills: []AgentSkill{{ID: "audit", Tags: []string{"declared"}}}}
	if err = b.setDeclared("critic", decl); err != nil {
		t.Fatal(err)
	}
	check := func(bus *Bus, want bool) {
		t.Helper()
		a, err := bus.Agent("critic")
		if err != nil || a.Endpoint != before.Endpoint || a.Capacity != before.Capacity || a.CardURL != before.CardURL {
			t.Fatalf("binding changed: %+v %v", a, err)
		}
		f, _ := bus.Discover("audit", "declared", "")
		if want && (len(f) != 1 || a.Metadata.Description != "custom" || a.Metadata.Skills[0].Name != "audit") {
			t.Fatalf("declared metadata missing: %+v %+v", a.Metadata, f)
		}
		if !want && (len(f) != 0 || a.Metadata.Description != "test agent" || a.Metadata.Skills[0].ID != "review") {
			t.Fatalf("adapter metadata not restored: %+v %+v", a.Metadata, f)
		}
	}
	check(b, true)
	if _, err = b.Refresh(ctx, "critic"); err != nil {
		t.Fatal(err)
	}
	if _, err = b.ProbeAgent(ctx, "critic"); err != nil {
		t.Fatal(err)
	}
	check(b, true)
	b.Close()
	again, err := openWithAdapters(ctx, cfg, adapters)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	check(again, true)
	if err = again.setDeclared("critic", decl); err != nil {
		t.Fatal(err)
	}
	if err = again.setDeclared("critic", nil); err != nil {
		t.Fatal(err)
	}
	check(again, false)
}

func TestDeclaredOverlayNotPersistedByACPRewrite(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Storage = t.TempDir()
	cfg.HealthInterval = 0
	b, err := openWithAdapters(context.Background(), cfg, map[string]execution.Adapter{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	a := Agent{ID: "dev", Protocol: "acp", Metadata: &AgentMetadata{Name: "dev"}, ACP: &ACPBinding{Runtime: "local"}, Endpoint: "local/s", CardURL: "local/s", Capacity: "local/s"}
	if err = b.writeACPAgent(a, true); err != nil {
		t.Fatal(err)
	}
	if err = b.setDeclared("dev", &Declared{Description: "d", Skills: []AgentSkill{{ID: "x", Tags: []string{"t"}}}}); err != nil {
		t.Fatal(err)
	}
	read, err := b.Agent("dev")
	if err != nil || read.Metadata.Description != "d" {
		t.Fatalf("overlay missing: %+v %v", read, err)
	}
	if err = b.writeACPAgent(read, false); err != nil { // as configureACP does on restart
		t.Fatal(err)
	}
	if err = b.setDeclared("dev", nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := b.Agent("dev"); got.Metadata.Description != "" || len(got.Metadata.Skills) != 0 {
		t.Fatalf("declared metadata leaked into stored base: %+v", got.Metadata)
	}
}
