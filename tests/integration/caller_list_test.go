package integration_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tbrandenburg/agentiplex/core"
	"github.com/tbrandenburg/agentiplex/internal/api"
	"github.com/tbrandenburg/agentiplex/internal/dashboard"
	"github.com/tbrandenburg/agentiplex/internal/security"
)

func TestDeliveryListExposesStoredCaller(t *testing.T) {
	b := open(t, config(t))
	registerPair(t, b)
	dir := t.TempDir()
	operator, alpha, beta, viewer := strings.Repeat("o", 48), strings.Repeat("a", 48), strings.Repeat("b", 48), strings.Repeat("v", 48)
	auth, err := security.New(security.Config{OperatorFile: secretFile(t, dir, "op", operator), AgentFiles: map[string]string{"alpha": secretFile(t, dir, "alpha", alpha), "beta": secretFile(t, dir, "beta", beta)}, ViewerFile: secretFile(t, dir, "viewer", viewer)})
	if err != nil {
		t.Fatal(err)
	}
	ui, err := dashboard.New(dashboard.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewUnstartedServer(nil)
	s.Config.Handler = api.HandlerSecure(b, ui, "https://"+s.Listener.Addr().String(), true, auth)
	s.StartTLS()
	defer s.Close()
	call := func(method, path, token, body string, want int) string {
		t.Helper()
		req, err := http.NewRequest(method, s.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := s.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != want {
			t.Fatalf("%s %s returned %d want %d: %s", method, path, resp.StatusCode, want, raw)
		}
		return string(raw)
	}
	var byAgent, byOperator core.Delivery
	if err := json.Unmarshal([]byte(call("POST", "/api/v1/messages", alpha, `{"target":"tester-1","text":"from alpha","idempotencyKey":"caller-alpha"}`, 202)), &byAgent); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(call("POST", "/api/v1/messages", operator, `{"target":"tester-1","text":"from operator","idempotencyKey":"caller-op"}`, 202)), &byOperator); err != nil {
		t.Fatal(err)
	}
	wait(t, b, byAgent.ID, "completed")
	wait(t, b, byOperator.ID, "completed")
	var list []core.DeliverySummary
	if err := json.Unmarshal([]byte(call("GET", "/api/v1/deliveries", operator, "", 200)), &list); err != nil {
		t.Fatal(err)
	}
	callers := map[string]string{}
	for _, d := range list {
		callers[d.ID] = d.Caller
	}
	if callers[byAgent.ID] != "alpha" || callers[byOperator.ID] != "" || len(callers) != 2 {
		t.Fatalf("list callers %v", callers)
	}
	var detail core.Delivery
	if err := json.Unmarshal([]byte(call("GET", "/api/v1/deliveries/"+byAgent.ID, alpha, "", 200)), &detail); err != nil || detail.Caller != "alpha" {
		t.Fatalf("detail caller %q %v", detail.Caller, err)
	}
	if raw := call("GET", "/api/v1/deliveries/"+byOperator.ID, operator, "", 200); strings.Contains(raw, `"caller"`) {
		t.Fatalf("operator detail has caller: %s", raw)
	}
	if raw := call("GET", "/api/v1/deliveries", operator, "", 200); strings.Count(raw, `"caller"`) != 1 {
		t.Fatalf("operator caller must be omitted: %s", raw)
	}
	// dashboard rows carry the caller without detail requests
	var snap struct {
		Deliveries []struct{ ID, Caller string } `json:"deliveries"`
	}
	if err := json.Unmarshal([]byte(call("GET", "/api/v1/dashboard", viewer, "", 200)), &snap); err != nil {
		t.Fatal(err)
	}
	dash := map[string]string{}
	for _, d := range snap.Deliveries {
		dash[d.ID] = d.Caller
	}
	if dash[byAgent.ID] != "alpha" || dash[byOperator.ID] != "" || len(dash) != 2 {
		t.Fatalf("dashboard callers %v", dash)
	}
	if cfg := call("GET", "/ui/dashboard.json", viewer, "", 200); !strings.Contains(cfg, `"name": "caller"`) && !strings.Contains(cfg, `"name":"caller"`) {
		t.Fatal("dashboard table lacks caller column")
	}
	// authorization unchanged
	call("GET", "/api/v1/deliveries", "", "", 401)
	call("GET", "/api/v1/deliveries", alpha, "", 403)
	call("GET", "/api/v1/deliveries", viewer, "", 403)
	call("GET", "/api/v1/deliveries/"+byAgent.ID, beta, "", 404)
	call("GET", "/api/v1/deliveries/"+byAgent.ID, "", "", 401)
}
