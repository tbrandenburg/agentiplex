package a2a

import (
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestOutboundOriginPolicy(t *testing.T) {
	c, err := New([]string{"https://agent.example:8443"}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"http://127.0.0.1:8001", "http://localhost:8001", "https://agent.example:8443/invoke"} {
		if _, err = c.check(u); err != nil {
			t.Errorf("rejected %s: %v", u, err)
		}
	}
	for _, u := range []string{"file:///etc/passwd", "http://169.254.169.254/", "http://agent.example:8443", "https://agent.example:443", "http://user:secret@localhost:8001", "http://localhost:8001/?q=x"} {
		if _, err = c.check(u); err == nil {
			t.Errorf("accepted %s", u)
		}
	}
}

func TestClientCredentialOriginAliases(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	token := strings.Repeat("a", 48)
	for p, value := range map[string]string{a: token, b: strings.Repeat("b", 48)} {
		if err := os.WriteFile(p, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	allowed := []string{"https://Agent.example"}
	c, err := NewWithCredentials(allowed, time.Second, map[string]string{"https://Agent.example": a, "https://agent.example:443/": a}, nil, "")
	if err != nil || len(c.tokens) != 1 || c.tokens["https://agent.example:443"] != token {
		t.Fatal("same-origin credential aliases failed")
	}
	for _, files := range []map[string]string{
		{"https://Agent.example": a, "https://agent.example:443": b},
		{"https://other.example": a},
		{"https://agent.example/card": a},
		{"http://localhost": a},
	} {
		if c, err := NewWithCredentials(allowed, time.Second, files, nil, ""); err == nil || c != nil {
			t.Fatal("invalid or unapproved credential origin accepted")
		}
	}
}

func TestClientMCPKeyCredentialOrigins(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	key := strings.Repeat("a", 48)
	for p, value := range map[string]string{a: key, b: strings.Repeat("b", 48)} {
		if err := os.WriteFile(p, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	allowed := []string{"https://Agent.example", "https://bearer.example"}
	c, err := NewWithCredentials(allowed, time.Second, map[string]string{"https://bearer.example": b}, map[string]string{"https://Agent.example": a, "https://agent.example:443/": a}, "")
	if err != nil || len(c.mcpKeys) != 1 || c.mcpKeys["https://agent.example:443"] != key || c.tokens["https://agent.example:443"] != "" {
		t.Fatal("API key and bearer origin separation failed")
	}
	for _, files := range []map[string]string{
		{"https://Agent.example": a, "https://agent.example:443": b},
		{"https://other.example": a},
		{"https://agent.example/card": a},
		{"http://localhost": a},
		{"https://agent.example": filepath.Join(dir, "missing")},
	} {
		if c, err := NewWithCredentials(allowed, time.Second, nil, files, ""); err == nil || c != nil {
			t.Fatal("invalid or unapproved key origin accepted")
		}
	}
	if c, err := NewWithCredentials(allowed, time.Second, map[string]string{"https://Agent.example": a}, map[string]string{"https://agent.example:443": b}, ""); err == nil || c != nil {
		t.Fatal("two credential schemes accepted for one origin")
	}
}

func TestMCPKeyRedirectNotFollowed(t *testing.T) {
	key := strings.Repeat("k", 48)
	var redirected atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected.Add(1)
		http.Error(w, "unexpected redirect", http.StatusBadRequest)
	}))
	defer other.Close()
	var requests atomic.Int32
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("X-MCP-Key") != key || r.Header.Get("Authorization") != "" {
			t.Error("expected only the configured API key")
		}
		http.Redirect(w, r, other.URL, http.StatusFound)
	}))
	defer target.Close()
	dir := t.TempDir()
	keyFile, caFile := filepath.Join(dir, "key"), filepath.Join(dir, "ca")
	if err := os.WriteFile(keyFile, []byte(key), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: target.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := NewWithCredentials(nil, 5*time.Second, nil, map[string]string{target.URL: keyFile}, caFile)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := c.Resolve(context.Background(), target.URL); err == nil {
		t.Fatal("redirect accepted as an Agent Card")
	}
	if requests.Load() != 1 || redirected.Load() != 0 {
		t.Fatal("redirect was followed or original endpoint was not reached")
	}
}
