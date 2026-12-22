package integration_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2aclient"
	"github.com/a2aproject/a2a-go/v2/a2aclient/agentcard"
	"github.com/tbrandenburg/agentiplex/internal/api"
	"github.com/tbrandenburg/agentiplex/internal/security"
)

// restClient discovers the HTTP+JSON interface from the card like an
// independent client would, and uses only that interface.
func restClient(t *testing.T, base string, hc *http.Client) *a2aclient.Client {
	t.Helper()
	ctx := context.Background()
	resolver := agentcard.NewResolver(hc)
	card, err := resolver.Resolve(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	var rest []*a2a.AgentInterface
	for _, i := range card.SupportedInterfaces {
		if i.ProtocolBinding == a2a.TransportProtocolHTTPJSON {
			rest = append(rest, i)
		}
	}
	if len(rest) != 1 {
		t.Fatalf("expected one HTTP+JSON interface: %+v", card.SupportedInterfaces)
	}
	c, err := a2aclient.NewFromEndpoints(ctx, rest, a2aclient.WithRESTTransport(hc))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Destroy() })
	return c
}

func rpcClient(t *testing.T, base string, hc *http.Client) *a2aclient.Client {
	t.Helper()
	c, err := a2aclient.NewFromEndpoints(context.Background(), []*a2a.AgentInterface{a2a.NewAgentInterface(base+"/a2a", a2a.TransportProtocolJSONRPC)}, a2aclient.WithJSONRPCTransport(hc))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Destroy() })
	return c
}

func TestA2AHTTPJSONSharesTasksAndIdempotencyWithJSONRPC(t *testing.T) {
	b := open(t, config(t))
	first, _ := registerPair(t, b)
	s, rpc := ingressClient(t, b)
	rest := restClient(t, s.URL, s.Client())
	ctx := context.Background()

	req := sendRequest("cross-binding", "tester-1", "over http+json", false)
	task := nativeSend(t, rest, req)
	if task.Status.State != a2a.TaskStateCompleted || first.calls.Load() != 1 {
		t.Fatalf("REST send: %+v calls %d", task.Status, first.calls.Load())
	}
	viaRPC := nativeTask(t, rpc, task.ID)
	viaREST := nativeTask(t, rest, task.ID)
	if viaRPC.ID != task.ID || viaREST.ID != task.ID || viaRPC.ContextID != viaREST.ContextID || len(viaREST.Artifacts) != 1 {
		t.Fatalf("bindings disagree: %+v %+v", viaRPC, viaREST)
	}
	again := nativeSend(t, rpc, req)
	if again.ID != task.ID || first.calls.Load() != 1 {
		t.Fatalf("duplicate across bindings: %s calls %d", again.ID, first.calls.Load())
	}
	if _, err := rest.SendMessage(ctx, sendRequest("cross-binding", "tester-1", "different", false)); !errors.Is(err, a2a.ErrInvalidParams) {
		t.Fatalf("REST conflicting payload: %v", err)
	}
	if _, err := rest.GetTask(ctx, &a2a.GetTaskRequest{ID: "missing"}); !errors.Is(err, a2a.ErrTaskNotFound) {
		t.Fatalf("REST unknown task: %v", err)
	}
	if _, err := rest.SendMessage(ctx, sendRequest("bad-target", "nobody", "x", true)); !errors.Is(err, a2a.ErrInvalidParams) {
		t.Fatalf("REST unknown target: %v", err)
	}
	invalid := &a2a.SendMessageRequest{Message: a2a.NewMessage(a2a.MessageRoleUser, a2a.NewDataPart(map[string]any{"operation": "bogus"}))}
	if _, err := rest.SendMessage(ctx, invalid); !errors.Is(err, a2a.ErrInvalidParams) {
		t.Fatalf("REST invalid input: %v", err)
	}
}

func TestA2AHTTPJSONSecureIsolationAndBrowserCORS(t *testing.T) {
	b := open(t, config(t))
	registerPair(t, b)
	dir := t.TempDir()
	alpha, beta := strings.Repeat("a", 48), strings.Repeat("b", 48)
	const allowed = "https://app.example"
	origins, err := security.NewOriginSet([]string{allowed})
	if err != nil {
		t.Fatal(err)
	}
	auth, err := security.New(security.Config{BrowserOrigins: origins, OperatorFile: secretFile(t, dir, "op", strings.Repeat("o", 48)),
		AgentFiles: map[string]string{"alpha": secretFile(t, dir, "alpha", alpha), "beta": secretFile(t, dir, "beta", beta)}})
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewUnstartedServer(nil)
	public := "https://" + s.Listener.Addr().String()
	s.Config.Handler = api.HandlerBrowser(b, nil, public, false, auth, origins)
	s.StartTLS()
	defer s.Close()
	as := func(token string) *http.Client {
		return &http.Client{Transport: authenticatedTransport{base: s.Client().Transport, token: token}, Timeout: 20 * time.Second}
	}
	restA, restB := restClient(t, public, as(alpha)), restClient(t, public, as(beta))
	rpcA, rpcB := rpcClient(t, public, as(alpha)), rpcClient(t, public, as(beta))
	task := nativeSend(t, restA, sendRequest("secure-rest", "tester-1", "alpha task", true))
	waitNative(t, rpcA, task.ID, a2a.TaskStateCompleted)
	for name, c := range map[string]*a2aclient.Client{"rest": restB, "jsonrpc": rpcB} {
		if _, err := c.GetTask(context.Background(), &a2a.GetTaskRequest{ID: task.ID}); !errors.Is(err, a2a.ErrTaskNotFound) {
			t.Fatalf("%s: other caller must get TaskNotFound, got %v", name, err)
		}
	}

	do := func(method, path, origin, token string, headers map[string]string, body string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, s.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := s.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		return resp
	}
	preflight := map[string]string{"Access-Control-Request-Method": "POST", "Access-Control-Request-Headers": "authorization,content-type,a2a-version"}
	ok := do("OPTIONS", "/a2a/rest/message:send", allowed, "", preflight, "")
	h := ok.Header
	if ok.StatusCode != 204 || h.Get("Access-Control-Allow-Origin") != allowed || h.Get("Vary") == "" ||
		!strings.Contains(h.Get("Access-Control-Allow-Headers"), "Authorization") || !strings.Contains(h.Get("Access-Control-Allow-Headers"), "A2A-Version") ||
		!strings.Contains(h.Get("Access-Control-Allow-Methods"), "POST") || h.Get("Access-Control-Max-Age") == "" || h.Get("Access-Control-Allow-Credentials") != "" {
		t.Fatalf("preflight %d %v", ok.StatusCode, h)
	}
	for _, o := range []string{"https://evil.example", "http://app.example", "null"} {
		bad := do("OPTIONS", "/a2a/rest/message:send", o, "", preflight, "")
		if bad.StatusCode != 403 || bad.Header.Get("Access-Control-Allow-Origin") != "" {
			t.Fatalf("preflight for %s: %d %v", o, bad.StatusCode, bad.Header)
		}
	}
	if r := do("OPTIONS", "/api/v1/agents", allowed, "", preflight, ""); r.Header.Get("Access-Control-Allow-Origin") != "" || r.StatusCode == 204 {
		t.Fatalf("CORS leaked beyond A2A paths: %d", r.StatusCode)
	}
	if r := do("GET", "/.well-known/agent-card.json", allowed, "", nil, ""); r.StatusCode != 200 || r.Header.Get("Access-Control-Allow-Origin") != allowed {
		t.Fatalf("card CORS: %d %v", r.StatusCode, r.Header)
	}
	if r := do("GET", "/.well-known/agent-card.json", "https://evil.example", "", nil, ""); r.StatusCode != 200 || r.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("card CORS for stranger: %v", r.Header)
	}
	body := `{"message":{"messageId":"browser-1","role":"ROLE_USER","parts":[{"data":{"operation":"send","target":"tester-1","text":"from browser"}}]},"configuration":{"returnImmediately":true}}`
	hdr := map[string]string{"Content-Type": "application/json", "A2A-Version": "1.0"}
	if r := do("POST", "/a2a/rest/message:send", allowed, "", hdr, body); r.StatusCode != 401 {
		t.Fatalf("browser request without credential: %d", r.StatusCode)
	}
	r := do("POST", "/a2a/rest/message:send", allowed, alpha, hdr, body)
	raw, _ := io.ReadAll(r.Body)
	if r.StatusCode != 200 || r.Header.Get("Access-Control-Allow-Origin") != allowed || !strings.Contains(string(raw), "browser-1") {
		t.Fatalf("browser send: %d %v %s", r.StatusCode, r.Header, raw)
	}
	if r := do("POST", "/a2a/rest/message:send", "https://evil.example", alpha, hdr, body); r.StatusCode != 403 {
		t.Fatalf("mutation from other origin: %d", r.StatusCode)
	}
	if r := do("POST", "/a2a", allowed, alpha, hdr, "{}"); r.StatusCode != 403 {
		t.Fatalf("JSON-RPC must stay closed to browser mutations: %d", r.StatusCode)
	}
}
