package ahpinterop

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// These are role instructions, not simulated model replies or a test-side
// coordinator. The receiving native runtime chooses and invokes its tools.
const mixedDeveloperRole = `You are the developer in a disposable mixed-protocol collaboration contract.
On "mixed: implement requirement", perform these tasks using only your native Agentiplex MCP tools.
1. Read get_state namespace mixed key requirement. The stored requirement is authoritative.
2. If it requires explicit reset, propose a latch until explicit reset; create put_state namespace mixed key proposal value latch-until-explicit-reset revision 0. If the read or write fails, stop and report failure.
3. After the write succeeds, send_message target reviewer text exactly "mixed: review proposal" idempotencyKey mixed-handover. Check that the tool returns a durable receipt.
4. Only after these operations succeed, end your turn with exactly "mixed finished developer". Do not emit commentary, use other tools, delegate more work or retry with a different key. Do not write the verdict yourself.`

const mixedReviewerRole = `You are the independent reviewer in a disposable mixed-protocol collaboration contract.
On "mixed: review proposal", use your native mcp tool with server agentiplex.
1. Call get_state with args {"namespace":"mixed","key":"proposal"}. Read the actual proposal. An explicit-reset latch is acceptable for this synthetic requirement.
2. If the proposal is latch-until-explicit-reset, create the verdict using put_state with args {"namespace":"mixed","key":"verdict","value":"approved-latched-reset","revision":0}. If the read or write fails or the proposal is unsuitable, stop and report failure.
3. Only after the verdict is stored, call send_message with args {"target":"architect","text":"mixed: conclude architecture","idempotencyKey":"mixed-handover"}. Check the receipt.
4. Only after success, reply exactly "mixed finished reviewer". No commentary, additional work, other tools or new idempotency key.`

// Each probe owns a fresh session with no MCP access. A successful probe
// selects exactly the configuration used by the developer, not a fallback
// inside a live collaboration turn.
func isolatedACPProbe(t *testing.T, provider, model string) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	args := []string{"--probe-acp", "--probe-provider", provider}
	if provider == "kilo" { args = append(args, "--live-model", model) }
	cmd := exec.CommandContext(ctx, os.Getenv("AHPD_TEST_RECEIVER"), args...)
	cmd.Env = []string{"PATH="+os.Getenv("PATH"), "LANG=C.UTF-8"}
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 75 &&
			strings.TrimSpace(string(out)) == provider+" initial isolated ACP probe provider.free-limit or provider.rate-limit" {
			t.Logf("%s isolated native ACP probe confirmed quota/rate limit", provider)
			return false
		}
		// The probe emits only bounded adapter diagnostic categories.
		var stderr string
		if errors.As(err, &exit) { stderr = strings.TrimSpace(string(exit.Stderr)) }
		t.Fatalf("isolated native ACP %s probe failed: %v (%.500s)", provider, err, stderr)
	}
	if strings.TrimSpace(string(out)) != provider+" isolated native ACP probe passed" { t.Fatal("missing exact ACP availability evidence") }
	t.Logf("%s isolated native ACP probe passed", provider)
	return true
}

func TestMixedProtocolLive(t *testing.T) {
	if os.Getenv("AHPD_TEST_MODE") != "mixed-live" { t.Skip("requires manual mixed real-model gate") }
	// The architect and reviewer always need Kilo. Test its tool round
	// trip once before allocating a team or invoking either ACP probe.
	kiloProbe(t)
	provider := "opencode"
	if !isolatedACPProbe(t, provider, "") {
		provider = "kilo"
		if !isolatedACPProbe(t, provider, kiloModel(t)) {
			t.Skip("Live mixed collaboration NOT VERIFIED: confirmed initial isolated OpenCode and Kilo quota/rate limits; no team activation")
		}
	}
	t.Logf("selected ACP developer provider=%s; fixed for entire mixed run", provider)
	runFoundation(t, "mixed-live", provider)
	t.Logf("PASS: real Kilo architect and reviewer, real native OpenCode developer provider=%s; one initial activation, three authenticated MCP handovers", provider)
}
