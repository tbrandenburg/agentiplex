package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRegisterGrammar(t *testing.T) {
	var bodies []map[string]string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		bodies = append(bodies, in)
		w.WriteHeader(201)
		io.WriteString(w, "{}")
	}))
	defer s.Close()
	run := func(args ...string) error {
		c := Command()
		c.SetOut(io.Discard)
		c.SetErr(io.Discard)
		c.SetArgs(append([]string{"--server", s.URL, "register"}, args...))
		return c.Execute()
	}
	for _, tc := range []struct {
		args []string
		want map[string]string
	}{
		{[]string{"a", "a2a", "http://h:1"}, map[string]string{"id": "a", "protocol": "a2a", "url": "http://h:1"}},
		{[]string{"a", "http://h:1"}, map[string]string{"id": "a", "protocol": "a2a", "url": "http://h:1"}},
		{[]string{"r", "ahp", "ws://h:2/ahp", "--chat", "ahp-chat:/c"}, map[string]string{"id": "r", "protocol": "ahp", "host": "ws://h:2/ahp", "chat": "ahp-chat:/c"}},
	} {
		bodies = nil
		if err := run(tc.args...); err != nil || len(bodies) != 1 {
			t.Fatalf("%v: %v %d", tc.args, err, len(bodies))
		}
		for k, v := range tc.want {
			if bodies[0][k] != v {
				t.Fatalf("%v: %s=%q want %q", tc.args, k, bodies[0][k], v)
			}
		}
		if len(bodies[0]) != len(tc.want) {
			t.Fatalf("%v: unexpected fields %v", tc.args, bodies[0])
		}
	}
	for name, args := range map[string][]string{
		"bad protocol":  {"x", "grpc", "http://h"},
		"ahp no chat":   {"x", "ahp", "ws://h/ahp"},
		"a2a with chat": {"x", "a2a", "http://h", "--chat", "ahp-chat:/c"},
		"one arg":       {"x"},
		"four args":     {"x", "a2a", "http://h", "extra"},
	} {
		bodies = nil
		err := run(args...)
		if err == nil || len(bodies) != 0 {
			t.Fatalf("%s: err=%v requests=%d", name, err, len(bodies))
		}
		if name == "bad protocol" && !strings.Contains(err.Error(), "unsupported protocol") {
			t.Fatal(err)
		}
	}
}
