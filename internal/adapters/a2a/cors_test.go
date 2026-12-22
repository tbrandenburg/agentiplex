package a2a

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/tbrandenburg/agentiplex/internal/security"
)

func TestCORSDisabledAndExactMatch(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	set, err := security.NewOriginSet([]string{"https://app.example:443", "http://localhost:5173"})
	if err != nil {
		t.Fatal(err)
	}
	h := CORS(set, next)
	for origin, want := range map[string]string{"https://app.example": "https://app.example", "http://localhost:5173": "http://localhost:5173", "http://localhost:5174": "", "https://app.example.evil": ""} {
		rec := httptest.NewRecorder()
		r := httptest.NewRequest("GET", AgentCardPath, nil)
		r.Header.Set("Origin", origin)
		h.ServeHTTP(rec, r)
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != want || rec.Header().Get("Vary") != "Origin" {
			t.Fatalf("%s: allow-origin %q vary %q", origin, got, rec.Header().Get("Vary"))
		}
	}
	rec := httptest.NewRecorder()
	r := httptest.NewRequest("OPTIONS", "/a2a", nil)
	r.Header.Set("Origin", "http://localhost:5173")
	r.Header.Set("Access-Control-Request-Method", "POST")
	h.ServeHTTP(rec, r)
	if rec.Code != 200 || rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("JSON-RPC path must not get CORS: %d %v", rec.Code, rec.Header())
	}
	if _, err := security.NewOriginSet([]string{"https://app.example/path"}); err == nil {
		t.Fatal("path accepted")
	}
	if _, err := security.NewOriginSet([]string{"*"}); err == nil {
		t.Fatal("wildcard accepted")
	}
	if CORS(nil, next) == nil {
		t.Fatal("nil set")
	}
}
