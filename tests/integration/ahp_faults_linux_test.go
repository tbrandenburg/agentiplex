//go:build linux

package integration_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/microsoft/agent-host-protocol/clients/go/ahp"
	"github.com/microsoft/agent-host-protocol/clients/go/ahptypes"
	"github.com/microsoft/agent-host-protocol/clients/go/ahpws"
	"github.com/tbrandenburg/agentiplex/core"
	adapter "github.com/tbrandenburg/agentiplex/internal/adapters/ahp"
)

type ahpFault struct {
	mode         string
	dispatched   atomic.Int32
	blockObserve atomic.Bool
	blocked      atomic.Int32
	echo         chan string
}

type ahpFaultMessage struct {
	Method string `json:"method"`
	Params struct {
		Channel         string  `json:"channel"`
		RejectionReason *string `json:"rejectionReason"`
		Origin          *struct {
			ClientID string `json:"clientId"`
		} `json:"origin"`
		Action struct {
			Type   string `json:"type"`
			TurnID string `json:"turnId"`
		} `json:"action"`
	} `json:"params"`
}

// Test-only transparent wire relay. All accepted turns, snapshots and
// terminal results come from the actual pinned upstream host. The relay
// neither synthesizes AHP responses nor starts a turn of its own.
func ahpFaultRelay(upstream, token, redirect string, faults map[string]*ahpFault, authorized, unauthorized *atomic.Int32) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			unauthorized.Add(1)
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		authorized.Add(1)
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, redirect, http.StatusTemporaryRedirect)
			return
		}
		if r.URL.Path != "/ahp" {
			http.NotFound(w, r)
			return
		}
		front, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer front.CloseNow()
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		back, _, err := websocket.Dial(ctx, upstream, nil)
		if err != nil {
			return
		}
		defer back.CloseNow()
		front.SetReadLimit(32 << 20)
		back.SetReadLimit(32 << 20)
		done := make(chan struct{}, 2)
		pump := func(src, dst *websocket.Conn, upstreamToClient bool) {
			defer func() { done <- struct{}{} }()
			for {
				kind, data, err := src.Read(ctx)
				if err != nil {
					return
				}
				var m ahpFaultMessage
				if kind == websocket.MessageText && json.Unmarshal(data, &m) == nil {
					f := faults[m.Params.Channel]
					if f != nil {
						switch {
						case !upstreamToClient && m.Method == "subscribe" && f.blockObserve.Load():
							f.blocked.Add(1)
							return // disconnect before observation receives any answer
						case !upstreamToClient && m.Method == "dispatchAction":
							f.dispatched.Add(1)
						case upstreamToClient && m.Method == "action" &&
							m.Params.Action.Type == "chat/turnStarted" &&
							m.Params.Origin != nil && strings.HasPrefix(m.Params.Origin.ClientID, "agentiplex-") &&
							m.Params.RejectionReason == nil:
							select {
							case f.echo <- m.Params.Action.TurnID:
							default:
							}
							switch f.mode {
							case "disconnect":
								return // host accepted, but executor never sees acceptance
							case "hold":
								continue // lose echo without closing socket until daemon dies
							case "transient":
								f.blockObserve.Store(true)
							}
						}
					}
				}
				if err := dst.Write(ctx, kind, data); err != nil {
					return
				}
			}
		}
		go pump(front, back, false)
		go pump(back, front, true)
		<-done
		cancel()
		_ = front.CloseNow()
		_ = back.CloseNow()
		<-done
	})
}

func writeAHPCert(t *testing.T, name string, cert *x509.Certificate) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name+".pem")
	if err := os.WriteFile(p, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	return p
}

// The default httptest certificate is valid for numeric loopback. A different
// explicitly trusted certificate without that IP SAN must still be rejected.
func wrongAHPHostnameServer(t *testing.T, hits *atomic.Int32) *httptest.Server {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		DNSNames: []string{"wrong.invalid"}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage:    x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	raw, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, "unexpected TLS success", http.StatusBadRequest)
	}))
	s.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{raw}, PrivateKey: key}}}
	s.StartTLS()
	t.Cleanup(s.Close)
	return s
}

func TestDaemonNativeAHPFaults(t *testing.T) {
	if os.Getenv("AGENTIPLEX_LIVE_AHP") != "1" {
		t.Skip("requires dedicated native AHP workflow")
	}
	host, workspace := os.Getenv("AHP_TEST_URL"), os.Getenv("AHP_TEST_WORKSPACE")
	if host == "" || !filepath.IsAbs(workspace) {
		t.Fatal("live AHP host and workspace required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	wire, err := ahpws.Connect(ctx, host)
	check(err)
	op, err := ahp.Connect(ctx, wire, ahp.DefaultConfig())
	check(err)
	defer func() {
		stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = op.Shutdown(stop)
	}()
	_, err = op.Initialize(ctx, "fault-test-independent-operator", []string{"1.0.0"}, nil)
	check(err)

	names := []string{"disconnect", "hold", "transient", "missing"}
	chats, sessions := map[string]string{}, map[string]string{}
	faults := map[string]*ahpFault{}
	workspaceURI := (&url.URL{Scheme: "file", Path: workspace}).String()
	for _, name := range names {
		chat, session := "ahp-chat:/fault-"+name, "ahp-session:/fault-"+name
		chats[name], sessions[name] = chat, session
		faults[chat] = &ahpFault{mode: name, echo: make(chan string, 8)}
		check(op.Request(ctx, "createSession", ahptypes.CreateSessionParams{
			Channel: session, WorkingDirectories: []string{workspaceURI},
		}, nil))
		check(op.Request(ctx, "createChat", ahptypes.CreateChatParams{Channel: session, Chat: chat}, nil))
	}
	snapshot := func(name string) *ahptypes.ChatState {
		t.Helper()
		chat := chats[name]
		r, _, err := op.Subscribe(ctx, chat)
		check(err)
		if r.Snapshot == nil || r.Snapshot.Resource != chat || r.Snapshot.State.Chat == nil {
			t.Fatal("missing authoritative native chat state")
		}
		check(op.Unsubscribe(ctx, chat))
		return r.Snapshot.State.Chat
	}
	dir := t.TempDir()
	token := rand.Text() + rand.Text()
	tokenPath, wrongTokenPath := filepath.Join(dir, "host.token"), filepath.Join(dir, "wrong.token")
	check(os.WriteFile(tokenPath, []byte(token), 0600))
	check(os.WriteFile(wrongTokenPath, []byte(rand.Text()+rand.Text()), 0600))
	var otherHits, otherAuth, authorized, unauthorized, badHostnameHits atomic.Int32
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherHits.Add(1)
		if r.Header.Get("Authorization") != "" {
			otherAuth.Add(1)
		}
		http.Error(w, "other origin", http.StatusUnauthorized)
	}))
	t.Cleanup(other.Close)
	relay := httptest.NewTLSServer(ahpFaultRelay(host, token, other.URL+"/ahp", faults, &authorized, &unauthorized))
	t.Cleanup(relay.Close)
	ca := writeAHPCert(t, "relay-ca", relay.Certificate())
	wss := "wss" + strings.TrimPrefix(relay.URL, "https") + "/ahp"
	origin := relay.URL
	credentials := map[string]string{origin: tokenPath}
	address := func(endpoint string) string {
		t.Helper()
		a, err := adapter.Address(endpoint, chats["disconnect"])
		check(err)
		return a
	}
	resolve := func(endpoint, caFile string, files map[string]string) error {
		t.Helper()
		c, err := adapter.New(nil, files, caFile)
		check(err)
		callCtx, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		_, err = c.ResolveAgent(callCtx, address(endpoint))
		return err
	}
	check(resolve(wss, ca, credentials))
	if authorized.Load() == 0 {
		t.Fatal("valid TLS bearer was not received")
	}
	beforeAuth, beforeUnauth := authorized.Load(), unauthorized.Load()
	for _, tc := range []struct {
		name, endpoint, caFile string
		files                  map[string]string
	}{
		{"missing CA", wss, "", credentials},
		{"missing bearer", wss, ca, nil},
		{"wrong bearer", wss, ca, map[string]string{origin: wrongTokenPath}},
		{"cross-origin redirect", strings.TrimSuffix(wss, "/ahp") + "/redirect", ca, credentials},
	} {
		if err := resolve(tc.endpoint, tc.caFile, tc.files); err == nil || strings.Contains(err.Error(), token) {
			t.Fatalf("%s did not fail safely", tc.name)
		}
	}
	if authorized.Load() != beforeAuth+1 || unauthorized.Load() != beforeUnauth+2 || otherHits.Load() != 0 {
		t.Fatal("CA, bearer or redirect enforcement did not match expectations")
	}
	otherWSS := "wss" + strings.TrimPrefix(other.URL, "https") + "/ahp"
	// httptest uses the same standard certificate for both servers.
	if err := resolve(otherWSS, ca, credentials); err == nil || otherHits.Load() != 1 || otherAuth.Load() != 0 {
		t.Fatal("credential escaped its HTTPS origin")
	}
	wrongHost := wrongAHPHostnameServer(t, &badHostnameHits)
	wrongCA := writeAHPCert(t, "wrong-host-ca", wrongHost.Certificate())
	wrongWSS := "wss" + strings.TrimPrefix(wrongHost.URL, "https") + "/ahp"
	if err := resolve(wrongWSS, wrongCA, map[string]string{wrongHost.URL: tokenPath}); err == nil || badHostnameHits.Load() != 0 {
		t.Fatal("trusted certificate with wrong hostname was accepted")
	}
	remote, err := adapter.Address("wss://remote.invalid/ahp", chats["disconnect"])
	check(err)
	remoteOrigin := "https://remote.invalid"
	for _, tc := range []struct {
		allowed []string
		files   map[string]string
		want    bool
	}{
		{nil, nil, false},
		{[]string{remoteOrigin}, nil, false},
		{nil, map[string]string{remoteOrigin: tokenPath}, false},
		{[]string{remoteOrigin}, map[string]string{remoteOrigin: tokenPath}, true},
	} {
		c, err := adapter.New(tc.allowed, tc.files, ca)
		check(err)
		if (c.CheckAddress(remote) == nil) != tc.want {
			t.Fatal("non-loopback origin/credential policy mismatch")
		}
	}
	t.Log("verified WSS CA and hostname validation, correct bearer, missing/wrong bearer rejection, redirect refusal and exact origin isolation")

	bin := filepath.Join(dir, "agentiplexd")
	if out, err := exec.CommandContext(ctx, "go", "build", "-mod=readonly", "-o", bin, "github.com/tbrandenburg/agentiplex/cmd/agentiplexd").CombinedOutput(); err != nil {
		t.Fatalf("build daemon: %v\n%s", err, out)
	}
	configPath := filepath.Join(dir, "config.yaml")
	config := fmt.Sprintf("server:\n  listen: '127.0.0.1:0'\nbroker:\n  storage: %q\nobservability:\n  dashboard: false\nregistry:\n  health_interval: 0s\n  agents:\n", filepath.Join(dir, "data"))
	for _, name := range names {
		config += fmt.Sprintf("    %s: {ahp_host: %q, ahp_chat: %q, outbound_token_file: %q}\n", name, wss, chats[name], tokenPath)
	}
	config += fmt.Sprintf("delivery:\n  ca_file: %q\n  timeout: 12s\n  retry_delay: 1s\n  task_poll_interval: 1s\n  workers: 4\n", ca)
	check(os.WriteFile(configPath, []byte(config), 0600))
	api, cmd := startDaemon(t, bin, configPath)
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	restart := func() {
		t.Helper()
		check(cmd.Process.Kill())
		_ = cmd.Wait()
		api, cmd = startDaemon(t, bin, configPath)
	}
	prompt := func(name string) string {
		return fmt.Sprintf("[AHP-TEST v1]\nRespond exactly with JSON: %q\nStream in exactly 20 chunks.\nWait 500 ms before every output chunk.\n[/AHP-TEST]", "fault "+name+" completed")
	}
	submit := func(name string) core.Delivery {
		t.Helper()
		var d core.Delivery
		if code := call(t, "POST", api+"/api/v1/messages", map[string]string{
			"target": name, "text": prompt(name), "idempotencyKey": "fault-" + name,
		}, &d); code != 202 || d.ID == "" {
			t.Fatalf("admission %s: %d %+v", name, code, d)
		}
		return d
	}
	get := func(id string) core.Delivery {
		t.Helper()
		var d core.Delivery
		if code := call(t, "GET", api+"/api/v1/deliveries/"+id, nil, &d); code != 200 {
			t.Fatalf("delivery lookup: %d", code)
		}
		raw, err := json.Marshal(d)
		check(err)
		if strings.Contains(string(raw), token) {
			t.Fatal("transport credential persisted in delivery")
		}
		return d
	}
	wait := func(id, state string) core.Delivery {
		t.Helper()
		var d core.Delivery
		acpEventually(t, state+" "+id, func() bool {
			d = get(id)
			if d.State != state && (d.State == "failed" || d.State == "uncertain" || d.State == "completed") {
				t.Fatalf("unexpected terminal delivery: %+v, want %s", d, state)
			}
			return d.State == state
		})
		return d
	}
	echo := func(name string) string {
		t.Helper()
		select {
		case id := <-faults[chats[name]].echo:
			if id == "" {
				t.Fatal("host echo lacked native turn ID")
			}
			return id
		case <-ctx.Done():
			t.Fatal("real host acceptance echo not seen at relay")
			return ""
		}
	}
	exact := func(name, id string) {
		t.Helper()
		acpEventually(t, "one completed native turn "+name, func() bool {
			s := snapshot(name)
			if s.ActiveTurn != nil {
				if s.ActiveTurn.Id != id {
					t.Fatal("unexpected active native turn")
				}
				return false
			}
			if len(s.Turns) == 0 {
				return false
			}
			if len(s.Turns) != 1 || s.Turns[0].Id != id || s.Turns[0].State != ahptypes.TurnStateComplete {
				t.Fatalf("wrong native turn count or state for %s", name)
			}
			var text strings.Builder
			for _, part := range s.Turns[0].ResponseParts {
				if markdown, ok := part.Value.(*ahptypes.MarkdownResponsePart); ok {
					text.WriteString(markdown.Content)
				}
			}
			if text.String() != "fault "+name+" completed" {
				t.Fatalf("wrong native result for %s", name)
			}
			return true
		})
	}
	retry := func(name string, previous core.Delivery) {
		t.Helper()
		d := submit(name)
		if d.ID != previous.ID || d.State != previous.State || d.TaskID != previous.TaskID || d.Attempts != 1 {
			t.Fatalf("retry changed durable outcome: %+v versus %+v", d, previous)
		}
	}

	// Host accepted a turn, but its echo never reached the daemon.
	d := submit("disconnect")
	nativeD := echo("disconnect")
	d = wait(d.ID, "uncertain")
	if d.TaskID != "" || d.Attempts != 1 || !strings.Contains(d.Detail, "no automatic replay") {
		t.Fatalf("ambiguous response misclassified: %+v", d)
	}
	exact("disconnect", nativeD)
	retry("disconnect", d)
	t.Log("lost acceptance echo: host executed once; durable uncertain delivery not replayed")

	// Crash while acceptance is still unknown. The real host has already
	// accepted, while JetStream must still say attempting.
	h := submit("hold")
	nativeH := echo("hold")
	if held := get(h.ID); held.State != "attempting" || held.TaskID != "" || held.Attempts != 1 {
		t.Fatalf("expected durable attempt before echo: %+v", held)
	}
	restart()
	h = wait(h.ID, "uncertain")
	if h.TaskID != "" || h.Attempts != 1 || !strings.Contains(h.Detail, "no automatic replay") {
		t.Fatalf("crash lost attempt intent: %+v", h)
	}
	exact("hold", nativeH)
	retry("hold", h)
	retry("disconnect", d)
	t.Log("SIGKILL before acceptance echo: durable attempt recovered as uncertain; original native turn executed once")

	// A temporary observation outage must retain the exact native reference
	// and reserve capacity. Once observation returns, finish without dispatch.
	tr := submit("transient")
	nativeT := echo("transient")
	acpEventually(t, "transient observation failure", func() bool {
		tr = get(tr.ID)
		if tr.State == "completed" || tr.State == "failed" || tr.State == "uncertain" {
			t.Fatalf("observation failure prematurely settled: %+v", tr)
		}
		return tr.State == "accepted" && tr.TaskID == nativeT && tr.PollFailures > 0
	})
	f := faults[chats["transient"]]
	if f.blocked.Load() == 0 || tr.Attempts != 1 || tr.ContextID != chats["transient"] {
		t.Fatal("transient failure did not preserve the accepted binding")
	}
	f.blockObserve.Store(false)
	tr = wait(tr.ID, "completed")
	if tr.TaskID != nativeT || tr.PollFailures != 0 || tr.Attempts != 1 {
		t.Fatalf("observation recovery changed native reference: %+v", tr)
	}
	exact("transient", nativeT)
	t.Log("transient observation loss retained accepted reference; recovered by observation only")

	// A real native operator removes a session after durable acceptance.
	// Its chat is now authoritatively missing, not merely unreachable.
	m := submit("missing")
	nativeM := echo("missing")
	m = wait(m.ID, "accepted")
	if m.TaskID != nativeM || m.ContextID != chats["missing"] {
		t.Fatal("incorrect known reference before loss")
	}
	if s := snapshot("missing"); s.ActiveTurn == nil || s.ActiveTurn.Id != nativeM {
		t.Fatal("native turn was not active before disposal")
	}
	check(op.Request(ctx, "disposeSession", ahptypes.DisposeSessionParams{Channel: sessions["missing"]}, nil))
	_, _, err = op.Subscribe(ctx, chats["missing"])
	if err == nil {
		t.Fatal("host did not remove the native chat")
	}
	m = wait(m.ID, "uncertain")
	if m.TaskID != nativeM || m.ContextID != chats["missing"] || m.Attempts != 1 ||
		!strings.Contains(m.Detail, "remote task lost") {
		t.Fatalf("authoritative loss failed to retain exact reference: %+v", m)
	}
	restart()
	retry("missing", m)
	retry("disconnect", d)
	retry("hold", h)
	retry("transient", tr)
	// Allow multiple delivery retry intervals after duplicate admissions.
	time.Sleep(2500 * time.Millisecond)
	for _, name := range names {
		if n := faults[chats[name]].dispatched.Load(); n != 1 {
			t.Fatalf("%s: sent %d native dispatches, want exactly one", name, n)
		}
	}
	exact("disconnect", nativeD)
	exact("hold", nativeH)
	exact("transient", nativeT)
	t.Log("authoritatively missing native chat: exact accepted reference retained as uncertain across restart; no redispatch in any fault case")
}
