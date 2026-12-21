package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseRegistryRejectsInvalidDeclarations(t *testing.T) {
	good := "registry:\n  namespace: x\n  agents:\n    pm: {url: \"https://pm.example.org\", token_file: /t/pm}\n    dev: {url: \"https://dev.example.org\"}\n  groups: {eng: [pm, dev]}\n  pools: {rev: [dev]}\n"
	r, err := ParseRegistry([]byte(good))
	if err != nil || len(r.Agents) != 2 || len(r.Groups["eng"]) != 2 || r.Pools["rev"][0] != "dev" || r.Agents["pm"].TokenFile != "/t/pm" {
		t.Fatalf("good registry: %+v %v", r, err)
	}
	if r, err = ParseRegistry([]byte("server: {listen: x}\n")); err != nil || len(r.Agents) != 0 {
		t.Fatalf("absent block: %+v %v", r, err)
	}
	cases := map[string]string{
		"unknown agent field":    "registry:\n  agents:\n    pm: {url: \"https://a.example\", role: x}\n",
		"unknown registry field": "registry:\n  agent: {}\n",
		"duplicate agent key":    "registry:\n  agents:\n    pm: {url: \"https://a.example\"}\n    pm: {url: \"https://b.example\"}\n",
		"duplicate field":        "registry:\n  agents:\n    pm: {url: \"https://a.example\", url: \"https://b.example\"}\n",
		"invalid id":             "registry:\n  agents:\n    Bad_ID: {url: \"https://a.example\"}\n",
		"missing url":            "registry:\n  agents:\n    pm: {token_file: /t}\n",
		"bad url scheme":         "registry:\n  agents:\n    pm: {url: \"ftp://a.example\"}\n",
		"url with query":         "registry:\n  agents:\n    pm: {url: \"https://a.example/?x=1\"}\n",
		"repeated member":        "registry:\n  agents:\n    pm: {url: \"https://a.example\"}\n  groups: {g: [pm, pm]}\n",
		"empty group":            "registry:\n  groups: {g: []}\n",
		"invalid collection id":  "registry:\n  pools: {\"B!\": [pm]}\n",
	}
	for name, in := range cases {
		if _, err := ParseRegistry([]byte(in)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestRegistryCredentialMerging(t *testing.T) {
	dir := t.TempDir()
	tok := func(name, v string) string {
		p := filepath.Join(dir, name)
		os.WriteFile(p, []byte(strings.Repeat(v, 48)), 0o600)
		return p
	}
	a1, a2, same := tok("a1", "a"), tok("a2", "b"), tok("a1copy", "a")
	r := Registry{Agents: map[string]AgentSpec{
		"pm":  {URL: "https://shared.example", TokenFile: "/in/pm", OutboundTokenFile: a1},
		"dev": {URL: "https://SHARED.example:443/", TokenFile: "/in/dev", OutboundTokenFile: same},
		"qa":  {URL: "https://qa.example", TokenFile: "/in/qa"},
	}}
	out, err := r.OutboundTokenFiles(nil)
	if err != nil || len(out) != 1 || out["https://shared.example:443"] == "" {
		t.Fatalf("shared origin with same secret: %v %v", out, err)
	}
	r.Agents["dev"] = AgentSpec{URL: "https://shared.example", TokenFile: "/in/dev", OutboundTokenFile: a2}
	if _, err = r.OutboundTokenFiles(nil); err == nil || !strings.Contains(err.Error(), "conflicting") {
		t.Fatalf("conflicting origin credentials accepted: %v", err)
	}
	if _, err = r.OutboundTokenFiles(map[string]string{"https://shared.example": a2}); err == nil {
		t.Fatal("conflict with delivery.token_files accepted")
	}
	r.Agents["dev"] = AgentSpec{URL: "http://plain.example", OutboundTokenFile: a1}
	if _, err = r.OutboundTokenFiles(nil); err == nil {
		t.Fatal("outbound credential over plain HTTP accepted")
	}

	in, err := r.AgentTokenFiles(map[string]string{"extra": "/in/extra"}, false)
	if err != nil || in["pm"] != "/in/pm" || in["extra"] != "/in/extra" || len(in) != 3 {
		t.Fatalf("merge: %v %v", in, err)
	}
	if _, err = r.AgentTokenFiles(map[string]string{"pm": "/in/other"}, false); err == nil {
		t.Fatal("agent credentialed twice accepted")
	}
	if _, err = r.AgentTokenFiles(nil, true); err == nil {
		t.Fatal("missing token_file accepted in secure mode")
	}
}

func TestRegistryOutboundCredentialOriginConflicts(t *testing.T) {
	dir := t.TempDir()
	a, b, same := filepath.Join(dir, "a"), filepath.Join(dir, "b"), filepath.Join(dir, "same")
	for p, value := range map[string]string{a: strings.Repeat("a", 48), b: strings.Repeat("b", 48), same: strings.Repeat("a", 48)} {
		if err := os.WriteFile(p, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	r := Registry{Agents: map[string]AgentSpec{"pm": {URL: "https://agent.example/card", OutboundTokenFile: a}}}
	for _, existing := range []map[string]string{
		{"https://Agent.example": a, "https://agent.example:443/": b},
		{"https://agent.example/card": a},
		{"https://agent.example:443": b},
		{"https://agent.example": filepath.Join(dir, "missing")},
	} {
		out, err := r.OutboundTokenFiles(existing)
		if err == nil || out != nil {
			t.Fatal("ambiguous or invalid credentials did not fail closed")
		}
	}
	out, err := r.OutboundTokenFiles(map[string]string{"https://Agent.example:443/": same, "https://agent.example": a})
	if err != nil || len(out) != 1 || out["https://agent.example:443"] != same {
		t.Fatal("same credential aliases did not merge deterministically")
	}
	for _, raw := range []string{"not-a-url", "http://agent.example", "https://agent.example/?q=1"} {
		r.Agents["pm"] = AgentSpec{URL: raw, OutboundTokenFile: a}
		if out, err := r.OutboundTokenFiles(nil); err == nil || out != nil {
			t.Fatal("invalid agent URL accepted")
		}
	}
}

func TestACPRegistryValidationAndEnvironment(t *testing.T) {
	const base = "runtimes:\n  local: {protocol: acp, command: [opencode, acp]}\nregistry:\n  agents:\n    lead: {runtime: local, cwd: /workspace/lead}\n    architect: {url: 'http://localhost:9001'}\n"
	if r, err := ParseRegistry([]byte(base)); err != nil || r.Agents["lead"].Runtime != "local" || len(r.Runtimes) != 1 {
		t.Fatalf("valid mixed declaration: %+v %v", r, err)
	}
	for name, in := range map[string]string{
		"both":                  strings.Replace(base, "cwd: /workspace/lead", "cwd: /workspace/lead, url: 'http://localhost:9001'", 1),
		"relative":              strings.Replace(base, "/workspace/lead", "workspace/lead", 1),
		"missing runtime":       strings.Replace(base, "runtime: local", "runtime: other", 1),
		"bad protocol":          strings.Replace(base, "protocol: acp", "protocol: ahp", 1),
		"no command":            strings.Replace(base, "[opencode, acp]", "[]", 1),
		"unknown runtime field": strings.Replace(base, "command: [opencode, acp]", "command: [opencode, acp], shell: true", 1),
		"outbound token":        strings.Replace(base, "cwd: /workspace/lead", "cwd: /workspace/lead, outbound_token_file: /token", 1),
		"reserved env":          strings.Replace(base, "command: [opencode, acp]", "command: [opencode, acp], pass_env: [AGENTIPLEX_OPERATOR_TOKEN]", 1),
	} {
		if _, err := ParseRegistry([]byte(in)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	t.Setenv("AGENTIPLEX_OPERATOR_TOKEN", "not-forwarded")
	t.Setenv("EXAMPLE_PROVIDER_TOKEN", "forwarded")
	t.Setenv("UNRELATED_SECRET", "not-forwarded")
	env, err := runtimeEnvironment(t.TempDir(), []string{"EXAMPLE_PROVIDER_TOKEN"})
	if err != nil {
		t.Fatal(err)
	}
	raw := strings.Join(env, "\n")
	if !strings.Contains(raw, "EXAMPLE_PROVIDER_TOKEN=forwarded") || strings.Contains(raw, "not-forwarded") {
		t.Fatal("environment allowlist violated")
	}
}

func TestRegistrationLimitConfig(t *testing.T) {
	base := "registry:\n  agents:\n    lead: {url: 'https://lead.internal', registration: {max_agents: "
	r, err := ParseRegistry([]byte(base + "5}}\n"))
	if err != nil || r.Agents["lead"].Registration.MaxAgents != 5 {
		t.Fatalf("registration config: %+v %v", r, err)
	}
	for _, v := range []string{"-1", "invalid"} {
		if _, err := ParseRegistry([]byte(base + v + "}}\n")); err == nil {
			t.Fatalf("accepted invalid limit %s", v)
		}
	}
}
