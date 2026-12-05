//go:build linux

package examples_test

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

// Use the same actor-owned contract observer as the local live tests. The
// workflow owns the processes; this test submits the objective and observes.
func TestDistributedDiscussionActors(t *testing.T) {
	if os.Getenv("AGENTIPLEX_DISTRIBUTED_DISCUSSION") != "1" {
		t.Skip("manual distributed experiment")
	}
	l := newLiveRun(t, "discussion-team")
	t.Cleanup(func() { _ = os.RemoveAll(l.run) })
	l.api = os.Getenv("AGENTIPLEX_SERVER")
	u, err := url.Parse(l.api)
	if err != nil || u.Scheme != "https" || u.Hostname() != "127.0.0.1" {
		t.Fatal("local HTTPS operator endpoint required")
	}
	ca, tokenFile := os.Getenv("AGENTIPLEX_CA_FILE"), os.Getenv("AGENTIPLEX_TOKEN_FILE")
	pem, err := os.ReadFile(ca)
	if err != nil {
		t.Fatal("cannot read CA")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		t.Fatal("invalid CA")
	}
	token, err := os.ReadFile(tokenFile)
	if err != nil {
		t.Fatal("cannot read operator credential")
	}
	l.client = &http.Client{Timeout: 5 * time.Second, Transport: acpOperatorTransport{base: &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}, token: strings.TrimSpace(string(token))}}
	l.env = append(l.env, "AGENTIPLEX_SERVER="+l.api, "AGENTIPLEX_CA_FILE="+ca, "AGENTIPLEX_TOKEN_FILE="+tokenFile)
	runDiscussionActors(l, l.example, "a2a")
}
