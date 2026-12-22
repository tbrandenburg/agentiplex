package integration_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tbrandenburg/agentiplex/internal/api"
	"github.com/tbrandenburg/agentiplex/internal/security"
)

// Request shapes of the unmodified @assistant-ui/react-a2a A2AClient (0.2.54)
// as sent by a browser from an allowed origin: a2a+json media types, the
// A2A-Version header, ':' routes and ProtoJSON error bodies.
func TestBrowserClientWireShapesAndErrors(t *testing.T) {
	cfg := config(t)
	cfg.HealthInterval = 0
	b := open(t, cfg)
	objectiveTeam(t, b)
	const origin = "http://app.example"
	origins, err := security.NewOriginSet([]string{origin})
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(nil)
	s.Config.Handler = api.HandlerBrowser(b, nil, "http://"+s.Listener.Addr().String(), false, nil, origins)
	t.Cleanup(s.Close)

	do := func(method, path string, h map[string]string, body string) (int, http.Header, string) {
		t.Helper()
		req, err := http.NewRequest(method, s.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", origin)
		for k, v := range h {
			req.Header.Set(k, v)
		}
		resp, err := s.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header, string(raw)
	}
	client := map[string]string{"Content-Type": "application/a2a+json", "Accept": "application/a2a+json, application/json", "A2A-Version": "1.0"}

	for _, route := range []struct{ method, path string }{
		{"POST", "/a2a/rest/message:send"}, {"POST", "/a2a/rest/message:stream"}, {"GET", "/a2a/rest/tasks"},
		{"GET", "/a2a/rest/tasks/t1"}, {"POST", "/a2a/rest/tasks/t1:cancel"}, {"GET", "/a2a/rest/tasks/t1:subscribe"},
	} {
		code, h, _ := do("OPTIONS", route.path, map[string]string{"Access-Control-Request-Method": route.method,
			"Access-Control-Request-Headers": "accept,content-type,a2a-version,authorization"}, "")
		if code != 204 || h.Get("Access-Control-Allow-Origin") != origin || !strings.Contains(h.Get("Access-Control-Allow-Methods"), route.method) {
			t.Fatalf("preflight %s %s: %d %v", route.method, route.path, code, h)
		}
	}

	code, h, raw := do("POST", "/a2a/rest/message:send", client, `{"message":{"messageId":"aui-1","role":"ROLE_USER","parts":[{"text":"Review this architecture."}]},"configuration":{"returnImmediately":true}}`)
	var sent struct{ Task struct{ ID string } }
	if err := json.Unmarshal([]byte(raw), &sent); err != nil || sent.Task.ID == "" || code != 200 || h.Get("Access-Control-Allow-Origin") != origin || !strings.Contains(raw, "TASK_STATE_") {
		t.Fatalf("send with a2a+json: %d %v %s", code, h, raw)
	}

	code, h, raw = do("GET", "/a2a/rest/tasks/does-not-exist", client, "")
	if code != 404 || h.Get("Access-Control-Allow-Origin") != origin || !strings.Contains(raw, `"error"`) || !strings.Contains(raw, "NOT_FOUND") {
		t.Fatalf("unknown task: %d %s", code, raw)
	}

	code, h, raw = do("POST", "/a2a/rest/tasks/"+sent.Task.ID+":cancel", client, "{}")
	if code < 400 || h.Get("Access-Control-Allow-Origin") != origin || !strings.Contains(raw, "FAILED_PRECONDITION") {
		t.Fatalf("cancel of running work must be a standard error: %d %s", code, raw)
	}
	code, _, raw = do("GET", "/a2a/rest/tasks/"+sent.Task.ID, client, "")
	if code != 200 || strings.Contains(raw, "CANCELED") {
		t.Fatalf("refused cancel must leave the task visible: %d %s", code, raw)
	}

	code, _, raw = do("GET", "/a2a/rest/tasks", client, "")
	if code != 200 || !strings.Contains(raw, sent.Task.ID) {
		t.Fatalf("list: %d %s", code, raw)
	}
}
