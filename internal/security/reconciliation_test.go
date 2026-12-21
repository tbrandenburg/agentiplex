package security

import "testing"

func TestAbandonOperatorOnly(t *testing.T) {
	path := "/api/v1/deliveries/example/abandon"
	if !roleAllowed("operator", "POST", path) || roleAllowed("agent", "POST", path) || roleAllowed("viewer", "POST", path) {
		t.Fatal("abandon must be operator-only")
	}
}

func TestAgentRegistrationIsOperatorOnly(t *testing.T) {
	for _, m := range []string{"POST", "DELETE"} {
		path := "/api/v1/agents"
		if !roleAllowed("operator", m, path) || roleAllowed("agent", m, path) || roleAllowed("viewer", m, path) {
			t.Fatalf("%s %s: command-backed registration must stay operator-only", m, path)
		}
	}
}
