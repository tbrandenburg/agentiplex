package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/tbrandenburg/agentiplex/internal/adapters/acp"
	"github.com/tbrandenburg/agentiplex/internal/adapters/execution"
)

// Probe the actual native OpenCode runtime in a separate disposable session
// with no MCP endpoint or credentials. The normal adapter supplies its
// allowlisted structured diagnostics; never infer quota from model text.
func probeACP(provider, model string) (bool, error) {
	root, err := os.MkdirTemp("", "mixed-acp-probe-")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(root)
	config := []byte(`{"$schema":"https://opencode.ai/config.json","model":{"providerID":"opencode","model":"big-pickle"},"default_agent":"probe","agents":{"probe":{"mode":"primary","description":"Isolated availability probe","system":"Reply only with the requested text. Never use tools.","permissions":[{"action":"*","resource":"*","effect":"deny"}]}},"plugins":[],"skills":[],"instructions":[],"snapshots":false,"warming":false}`)
	var native map[string]any
	if err = json.Unmarshal(config, &native); err != nil {
		return false, err
	}
	switch provider {
	case "opencode":
		if model != "" {
			return false, errors.New("unexpected OpenCode model override")
		}
	case "kilo":
		if !strings.HasSuffix(model, ":free") || strings.ContainsAny(model, " \t\r\n") {
			return false, errors.New("explicitly free Kilo model required")
		}
		native["model"] = "kilo/nemotron"
		native["providers"] = map[string]any{"kilo": map[string]any{
			"package":  "@opencode/ai/providers/openai-compatible",
			"settings": map[string]string{"baseURL": "https://ai-gateway.kilo.ai/api/v1"},
			"models":   map[string]any{"nemotron": map[string]string{"modelID": model}},
		}}
	default:
		return false, errors.New("unknown ACP probe provider")
	}
	config, err = json.Marshal(native)
	if err != nil {
		return false, err
	}
	if err = os.WriteFile(filepath.Join(root, "opencode.json"), config, 0600); err != nil {
		return false, err
	}
	binary, err := exec.LookPath("opencode")
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	cmd := exec.Command(binary, "acp")
	cmd.Dir = root
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "XDG_CONFIG_HOME=" + filepath.Join(root, ".config"), "XDG_DATA_HOME=" + filepath.Join(root, ".local", "share"), "XDG_STATE_HOME=" + filepath.Join(root, ".local", "state"), "XDG_CACHE_HOME=" + filepath.Join(root, ".cache"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0", "LANG=C.UTF-8"}
	rt, err := acp.StartManaged(ctx, "probe", cmd)
	if err != nil {
		return false, errors.New("isolated ACP initialization failed")
	}
	defer rt.Close()
	target, err := rt.NewSession(ctx, root, execution.Metadata{Name: "probe"})
	if err != nil {
		return false, errors.New("isolated ACP session creation failed")
	}
	const id = "mixed-isolated-probe"
	const marker = "mixed-probe-ok"
	_, err = rt.Submit(ctx, execution.Request{Target: target, ID: id, Text: "Without tools, reply exactly " + marker})
	if err != nil {
		return false, errors.New("isolated ACP probe submission failed")
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		result, err := rt.Observe(ctx, execution.Ref{Target: target, ID: id})
		if err != nil || result == nil || result.ID != id || result.ContextID == "" {
			return false, errors.New("isolated ACP probe reference lost")
		}
		if result.State != "accepted" {
			var native struct{ Text string }
			if json.Unmarshal(result.Native, &native) != nil {
				return false, errors.New("invalid isolated ACP probe result")
			}
			if result.Observed && result.State == "completed" && strings.TrimSpace(native.Text) == marker {
				return false, nil
			}
			if result.Observed && result.State == "uncertain" && strings.TrimSpace(native.Text) == "" && initialProbeQuota(result.Detail) {
				return true, nil
			}
			return false, fmt.Errorf("isolated ACP probe did not complete: %s (%s)", result.State, result.Detail)
		}
		select {
		case <-ctx.Done():
			return false, errors.New("isolated ACP probe timeout")
		case <-ticker.C:
		}
	}
}

func initialProbeQuota(detail string) bool {
	const prefix = "ACP prompt outcome unknown; no automatic replay (ACP error code -32603, "
	for _, category := range []string{"provider.free-limit", "provider.rate-limit"} {
		for _, suffix := range []string{")", ", free usage limit)", ", rate limit)"} {
			if detail == prefix+category+suffix {
				return true
			}
		}
	}
	return false
}
