package buildversion_test

import (
	"bytes"
	"testing"

	"github.com/spf13/cobra"
	"github.com/tbrandenburg/agentiplex/internal/buildversion"
	"github.com/tbrandenburg/agentiplex/internal/cli"
	"github.com/tbrandenburg/agentiplex/internal/daemon"
)

func TestVersionFlags(t *testing.T) {
	t.Setenv("AGENTIPLEX_SERVER", "invalid-origin")
	t.Setenv("AGENTIPLEX_TOKEN_FILE", "/nonexistent/token")

	for _, tc := range []struct {
		name       string
		newCommand func() *cobra.Command
		args       []string
	}{
		{"agentiplex", cli.Command, nil},
		{"agentiplexd", daemon.Command, []string{"--config", "/nonexistent/config"}},
	} {
		for _, flag := range []string{"--version", "-v"} {
			t.Run(tc.name+"/"+flag, func(t *testing.T) {
				cmd := tc.newCommand()
				var out, stderr bytes.Buffer
				cmd.SetOut(&out)
				cmd.SetErr(&stderr)
				cmd.SetArgs(append(append([]string(nil), tc.args...), flag))
				if err := cmd.Execute(); err != nil {
					t.Fatal(err)
				}
				if want := tc.name + " version " + buildversion.Version() + "\n"; out.String() != want {
					t.Fatalf("stdout = %q, want %q", out.String(), want)
				}
				if stderr.Len() != 0 {
					t.Fatalf("unexpected stderr: %s", stderr.String())
				}
			})
		}
	}
}
