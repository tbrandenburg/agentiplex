package daemon

import (
	"bytes"
	"testing"
)

func TestCLIOnlyEnvDoesNotShadowServerKeys(t *testing.T) {
	// given CLI-only variables and a daemon-scoped override
	t.Setenv("AGENTIPLEX_SERVER", "https://127.0.0.1:19080")
	t.Setenv("AGENTIPLEX_CA_FILE", "/cli/ca.pem")
	t.Setenv("AGENTIPLEX_TOKEN_FILE", "/cli/token")
	t.Setenv("AGENTIPLEX_BROKER_REPLICAS", "3")
	v := newViper(map[string]any{"server.listen": "127.0.0.1:8080", "broker.ca_file": "", "broker.replicas": 1})
	v.SetConfigType("yaml")
	// when the config file sets server.listen
	if err := v.ReadConfig(bytes.NewReader([]byte("server:\n  listen: 127.0.0.1:9\n"))); err != nil {
		t.Fatal(err)
	}
	// then CLI-only variables are ignored and documented ones still apply
	if got := v.GetString("server.listen"); got != "127.0.0.1:9" {
		t.Fatalf("server.listen = %q", got)
	}
	if got := v.GetString("broker.ca_file"); got != "" {
		t.Fatalf("broker.ca_file = %q", got)
	}
	if got := v.GetInt("broker.replicas"); got != 3 {
		t.Fatalf("broker.replicas = %d", got)
	}
}
