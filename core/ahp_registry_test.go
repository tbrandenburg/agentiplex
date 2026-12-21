package core

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/tbrandenburg/agentiplex/internal/adapters/ahp"
)

func TestAHPRegistryValidation(t *testing.T) {
	const good = "registry:\n  agents:\n    reviewer: {ahp_host: 'ws://127.0.0.1:8787/ahp', ahp_chat: 'ahp-chat:/existing'}\n"
	if _, err := ParseRegistry([]byte(good)); err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string]string{
		"missing chat":         strings.Replace(good, ", ahp_chat: 'ahp-chat:/existing'", "", 1),
		"missing host":         strings.Replace(good, "ahp_host: 'ws://127.0.0.1:8787/ahp', ", "", 1),
		"mixed URL":            strings.Replace(good, "ahp_chat:", "url: 'http://localhost:9000', ahp_chat:", 1),
		"mixed runtime":        strings.Replace(good, "ahp_chat:", "runtime: local, ahp_chat:", 1),
		"mixed cwd":            strings.Replace(good, "ahp_chat:", "cwd: /tmp, ahp_chat:", 1),
		"remote plaintext":     strings.Replace(good, "127.0.0.1", "example.org", 1),
		"query":                strings.Replace(good, "/ahp'", "/ahp?token=secret'", 1),
		"user info":            strings.Replace(good, "127.0.0.1", "user:secret@127.0.0.1", 1),
		"not chat":             strings.Replace(good, "ahp-chat:", "ahp-session:", 1),
		"plaintext credential": strings.Replace(good, "ahp_chat:", "outbound_token_file: /token, ahp_chat:", 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseRegistry([]byte(raw)); err == nil {
				t.Fatal("invalid declaration accepted")
			}
		})
	}
}

func TestRegisterBindingRejectsBeforeMutation(t *testing.T) {
	b := retentionBus(t)
	for name, in := range map[string][5]string{
		"unknown protocol": {"x", "acp", "", "", ""},
		"a2a with chat":    {"x", "a2a", "http://127.0.0.1:1", "", "ahp-chat:/c"},
		"a2a without url":  {"x", "a2a", "", "", ""},
		"ahp with url":     {"x", "ahp", "http://127.0.0.1:1", "ws://127.0.0.1:1/ahp", "ahp-chat:/c"},
		"ahp no chat":      {"x", "ahp", "", "ws://127.0.0.1:1/ahp", ""},
		"ahp bad chat":     {"x", "ahp", "", "ws://127.0.0.1:1/ahp", "chat"},
		"ahp remote plain": {"x", "ahp", "", "ws://example.org/ahp", "ahp-chat:/c"},
		"ahp unreachable":  {"x", "ahp", "", "ws://127.0.0.1:1/ahp", "ahp-chat:/c"},
		"bad id":           {"../x", "ahp", "", "ws://127.0.0.1:1/ahp", "ahp-chat:/c"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := b.RegisterBinding(context.Background(), in[0], in[1], in[2], in[3], in[4], "", "", nil); !errors.Is(err, ErrInvalid) {
				t.Fatalf("want ErrInvalid, got %v", err)
			}
			if agents, _ := b.Agents("", ""); len(agents) != 0 {
				t.Fatalf("registry mutated: %+v", agents)
			}
		})
	}
}

func TestPersistedDynamicAHPBindingRevalidatedAtStartup(t *testing.T) {
	const host, chat = "ws://127.0.0.1:8787/ahp", "ahp-chat:/existing"
	address, err := ahp.Address(host, chat)
	if err != nil {
		t.Fatal(err)
	}
	open := func(dir string, reg Registry) (*Bus, error) {
		cfg := DefaultConfig()
		cfg.Storage, cfg.BrokerSync = dir, time.Minute
		return OpenConfigured(context.Background(), cfg, reg)
	}
	put := func(dir string, a Agent) {
		b, err := open(dir, Registry{})
		if err != nil {
			t.Fatal(err)
		}
		defer b.Close()
		raw, _ := json.Marshal(a)
		if _, err := b.store.Registry.Create(a.ID, raw); err != nil {
			t.Fatal(err)
		}
	}
	good := Agent{ID: "rev", Protocol: "ahp", CardURL: address, Endpoint: address, Capacity: "http://127.0.0.1:8787#" + chat}
	for name, tc := range map[string]struct {
		agent Agent
		reg   Registry
		ok    bool
	}{
		"dynamic binding restored without declaration": {good, Registry{}, true},
		"declared identical binding re-applies":        {good, Registry{Agents: map[string]AgentSpec{"rev": {AHPHost: host, AHPChat: chat}}}, true},
		"declared other chat refused":                  {good, Registry{Agents: map[string]AgentSpec{"rev": {AHPHost: host, AHPChat: "ahp-chat:/other"}}}, false},
		"capacity mismatch refused":                    {Agent{ID: "rev", Protocol: "ahp", CardURL: address, Endpoint: address, Capacity: "bogus"}, Registry{}, false},
		"non-canonical address refused":                {Agent{ID: "rev", Protocol: "ahp", CardURL: "ws://example.org/x#c", Endpoint: "ws://example.org/x#c", Capacity: "x"}, Registry{}, false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			put(dir, tc.agent)
			b, err := open(dir, tc.reg)
			if b != nil {
				b.Close()
			}
			if (err == nil) != tc.ok {
				t.Fatalf("ok=%v err=%v", tc.ok, err)
			}
		})
	}
}
