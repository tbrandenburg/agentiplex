//go:build linux

package examples_test

import (
	"bufio"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tbrandenburg/agentiplex/core"
)

// Existing operator authentication is reused for REST, CLI and the read-only
// contract watch. The agents never receive the operator credential.
type acpOperatorTransport struct {
	base  http.RoundTripper
	token string
}

func (a acpOperatorTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+a.token)
	return a.base.RoundTrip(req)
}

func TestLiveACPActors(t *testing.T) {
	if os.Getenv("AGENTIPLEX_LIVE_ACP_ACTORS") != "1" {
		t.Skip("opt in to real native ACP collaboration")
	}
	runNativeACPActors(t, false)
}

func TestScriptedACPActors(t *testing.T) {
	if os.Getenv("AGENTIPLEX_LIVE_ACP_ACTORS") != "1" {
		t.Skip("opt in to real native ACP runtime")
	}
	runNativeACPActors(t, true)
}

func runNativeACPActors(t *testing.T, scripted bool) {
	t.Helper()
	l := newLiveRun(t, "discussion-team")
	t.Cleanup(func() { _ = os.RemoveAll(l.run) })
	for _, name := range []string{"agentiplexd", "agentiplex"} {
		l.build(name, "./cmd/"+name)
	}
	binary, err := exec.LookPath("opencode")
	if err != nil {
		t.Fatal(err)
	}
	binary, err = filepath.Abs(binary)
	if err != nil {
		t.Fatal(err)
	}
	secrets := filepath.Join(l.run, "secrets")
	if err = os.Mkdir(secrets, 0700); err != nil {
		t.Fatal(err)
	}
	tokens := map[string]string{}
	for _, id := range []string{"operator", "lead", "expert", "critic"} {
		var bytes [32]byte
		if _, err = rand.Read(bytes[:]); err != nil {
			t.Fatal(err)
		}
		token := hex.EncodeToString(bytes[:])
		tokens[id] = token
		if err = os.WriteFile(filepath.Join(secrets, id), []byte(token+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// Report bounded, sanitized native log evidence only on failure. Synthetic
	// inputs and ephemeral credentials; never upload the raw runtime home.
	defer func() {
		if t.Failed() {
			logACPNativeFailure(t, l.run)
		}
	}()
	cert, key := filepath.Join(secrets, "server.crt"), filepath.Join(secrets, "server.key")
	// Ephemeral private trust root for this loopback test, never skip TLS verification.
	if out, err := commandOutput(secrets, 30*time.Second, l.env, "openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-sha256", "-days", "1", "-subj", "/CN=localhost", "-addext", "subjectAltName=DNS:localhost,IP:127.0.0.1", "-addext", "basicConstraints=critical,CA:TRUE", "-keyout", key, "-out", cert); err != nil {
		t.Fatalf("generate test certificate: %v\n%s", err, out)
	}
	if err = os.Chmod(key, 0600); err != nil {
		t.Fatal(err)
	}
	pem, err := os.ReadFile(cert)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		t.Fatal("invalid local CA")
	}
	l.client = &http.Client{Timeout: 5 * time.Second, Transport: acpOperatorTransport{base: &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}, token: tokens["operator"]}}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	l.api = "https://" + addr
	// OpenCode runs with its private HOME; trust only the additional local
	// certificate while preserving provider trust. No insecure TLS override.
	l.env = append(l.env, "NODE_EXTRA_CA_CERTS="+cert, "OPENCODE_LOG_LEVEL=DEBUG")
	// Test-only exec wrapper redirects native stderr, not ACP stdout. exec
	// preserves the managed child PID and parent-death behavior.
	wrapper := filepath.Join(l.run, "native-acp")
	if err = os.WriteFile(wrapper, []byte("#!/bin/sh\nexec \"$@\" 2> \"$HOME/native.stderr.log\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	config := fmt.Sprintf("server:\n  listen: %q\n  public_url: %q\n  tls_cert_file: %q\n  tls_key_file: %q\nprotocols: {mcp: {enabled: true}}\nobservability: {dashboard: false}\nbroker: {storage: %q}\nsecurity: {operator_token_file: %q}\nruntimes:\n  local:\n    protocol: acp\n    command: [%q, %q, acp, --print-logs]\n    pass_env: [NODE_EXTRA_CA_CERTS, OPENCODE_LOG_LEVEL]\nregistry:\n  health_interval: 0s\n  agents:\n", addr, l.api, cert, key, filepath.Join(l.run, "jetstream"), filepath.Join(secrets, "operator"), wrapper, binary)
	var modelURL string
	if scripted {
		modelURL = startACPIdentityModel(t, l)
	}
	// The same pre-admission choice as the six-turn native recall test.
	// Never apply this selection to the deterministic local model fixture.
	var selected struct{ Model, Providers json.RawMessage }
	if path := os.Getenv("AGENTIPLEX_LIVE_ACP_MODEL_CONFIG"); !scripted && path != "" {
		if *liveModel != "" {
			t.Fatal("cannot combine selected ACP configuration and -model")
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(raw, &selected); err != nil || len(selected.Model) == 0 || string(selected.Model) == "null" {
			t.Fatal("invalid selected ACP model configuration", err)
		}
		t.Logf("Selected native ACP model: %s", selected.Model)
	}
	workspace := filepath.Join(l.run, "workspace")
	if err = os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"lead", "expert", "critic"} {
		dir := filepath.Join(workspace, id)
		if err = os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		// Native directory-scoped config. Same server name, distinct credential
		// file in each directory; never include bearer values in prompts.
		permissions := []map[string]string{{"action": "*", "resource": "*", "effect": "deny"}}
		for _, tool := range []string{"discover_agents", "get_state", "put_state", "send_message", "get_delivery", "note", "read_notes"} {
			permissions = append(permissions, map[string]string{"action": "agentiplex_" + tool, "resource": "*", "effect": "allow"})
		}
		native := map[string]any{
			"$schema":       "https://opencode.ai/config.json",
			"model":         map[string]string{"providerID": "opencode", "model": "big-pickle"},
			"default_agent": id,
			"agents":        map[string]any{id: map[string]any{"mode": "primary", "description": id, "system": string(l.read("roles", id+".md")), "permissions": permissions}},
			"plugins":       []any{}, "skills": []any{}, "instructions": []any{}, "snapshots": false, "warming": false,
			"mcp": map[string]any{"timeout": map[string]int{"execution": 600000}, "servers": map[string]any{"agentiplex": map[string]any{
				"type": "remote", "url": l.api + "/mcp", "oauth": false, "codemode": false, "protocol": "auto", "headers": map[string]string{"Authorization": "Bearer {file:" + filepath.Join(secrets, id) + "}"},
			}}},
		}
		if !scripted && *liveModel != "" {
			provider, model, ok := strings.Cut(*liveModel, "/")
			if !ok || provider == "" || model == "" {
				t.Fatal("model must be provider/model")
			}
			native["model"] = map[string]string{"providerID": provider, "model": model}
		}
		if len(selected.Model) > 0 {
			native["model"] = selected.Model
			if len(selected.Providers) > 0 {
				native["providers"] = selected.Providers
			}
		}
		if scripted {
			native["model"] = "mock/m"
			native["providers"] = map[string]any{"mock": map[string]any{"package": "@opencode/ai/providers/openai-compatible", "settings": map[string]string{"baseURL": modelURL + "/v1", "apiKey": "synthetic"}, "models": map[string]any{"m": map[string]any{}}}}
		}
		raw, err := json.MarshalIndent(native, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, "opencode.json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
		config += fmt.Sprintf("    %s: {runtime: local, cwd: %q, token_file: %q}\n", id, dir, filepath.Join(secrets, id))
	}
	config += "delivery: {timeout: 60s, retry_delay: 1s, task_poll_interval: 1s}\n"
	cfgPath := filepath.Join(l.run, "team.yaml")
	if err = os.WriteFile(cfgPath, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	l.daemon = l.spawn("daemon", l.run, l.env, filepath.Join(l.run, "agentiplexd"), "--config", cfgPath)
	// Cleanup is LIFO: the daemon stops before the private directory is removed.
	if err = l.waitReady(l.daemon, l.api+"/readyz", 120*time.Second); err != nil {
		t.Fatal(err)
	}
	var agents []core.Agent
	if err = l.get(l.api+"/api/v1/agents", &agents); err != nil || len(agents) != 3 {
		t.Fatalf("native roster: %v (%d agents)", err, len(agents))
	}
	targets := map[string]bool{}
	for _, a := range agents {
		if a.Protocol != "acp" || a.ACP == nil || a.ACP.Runtime != "local" || a.Reachability != "reachable" || a.Endpoint == "" || targets[a.Endpoint] {
			t.Fatalf("invalid native binding for %s", a.ID)
		}
		targets[a.Endpoint] = true
	}
	// The shared observer executes the existing README's three operator
	// commands. Its only subsequent writes are a retry of the original key.
	for _, name := range []string{"objective-actors.md", "contract-actors.md"} {
		if err = os.WriteFile(filepath.Join(workspace, name), l.read(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// Prepend built CLI to PATH without exposing operator credentials to the runtime.
	for i, v := range l.env {
		if strings.HasPrefix(v, "PATH=") {
			l.env[i] = "PATH=" + l.run + ":" + strings.TrimPrefix(v, "PATH=")
		}
	}
	l.env = append(l.env, "AGENTIPLEX_SERVER="+l.api, "AGENTIPLEX_TOKEN_FILE="+filepath.Join(secrets, "operator"), "AGENTIPLEX_CA_FILE="+cert)
	if scripted {
		verifyACPIdentityChain(l)
		return
	}
	runDiscussionActors(l, workspace, "acp")
}

// Only log lines with known diagnostic markers. Do not copy entire logs,
// config, prompts, headers, response bodies, or private runtime files.
func logACPNativeFailure(t *testing.T, root string) {
	t.Helper()
	count, files := 0, 0
	seen := map[string]bool{}
	_ = filepath.WalkDir(filepath.Join(root, "jetstream", "acp"), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !d.Type().IsRegular() || !strings.HasSuffix(path, ".log") || count >= 40 {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		files++
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return nil
		}
		if info.Size() > 256<<10 {
			_, _ = f.Seek(-256<<10, io.SeekEnd)
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 4096), 256<<10)
		for sc.Scan() && count < 40 {
			line := sc.Text()
			lower := strings.ToLower(line)
			// Emit categories, not arbitrary native text that might include a
			// provider secret. ACP numeric error codes are in the receipt.
			for _, marker := range []string{"certificate", "self signed", "unable to verify", "connection refused", "econnrefused", "401 unauthorized", "403 forbidden", "invalid config", "invalid schema", "provider.auth", "provider.invalid-request", "provider.no-route", "provider.internal", "provider.transport", "provider.free-limit", "provider.rate-limit", "mcp connection failed", "mcp connected", "mcp session expired", "failed to reload mcp", "no primary agents", "no models", "agent not found", "model not found", "rate limit", "too many requests", "free usage limit", "tool not found", "permission denied", "permission.rejected", "invalid tool", "invalid argument", "context length", "bad request", "status=400", "status=401", "status=403", "status=429", "status=500", "request timeout", "internal service failure", "fetch failed", "tool.execution"} {
				if strings.Contains(lower, marker) && !seen[marker] {
					t.Logf("native diagnostic: %s", marker)
					seen[marker] = true
					count++
				}
			}
		}
		return nil
	})
	t.Logf("native diagnostic scan: %d log files, %d distinct categories", files, count)
}
