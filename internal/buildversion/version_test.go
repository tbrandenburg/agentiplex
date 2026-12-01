package buildversion

import "testing"

func TestReleaseVersion(t *testing.T) {
	old := release
	t.Cleanup(func() { release = old })
	release = "v1.2.3-rc.1"
	if got := Version(); got != release {
		t.Fatalf("Version() = %q, want %q", got, release)
	}
}
