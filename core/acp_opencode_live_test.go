package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	native "github.com/tbrandenburg/agentiplex/internal/adapters/acp"
	"github.com/tbrandenburg/agentiplex/internal/adapters/execution"
)

// Opt-in model-backed acceptance: exactly one real opencode acp subprocess,
// three independently registered sessions and two turns in each. The ordinary
// test suite remains provider-free; the wire fixture tests exact concurrency
// and crash semantics without relying on model behavior.
func TestOpenCodeACPLive(t *testing.T) {
	if os.Getenv("AGENTIPLEX_LIVE_ACP") != "1" {
		t.Skip("set AGENTIPLEX_LIVE_ACP=1 to run six synthetic OpenCode model turns")
	}
	binary, err := exec.LookPath("opencode")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()

	// A single disposable workspace deliberately shared by all sessions.
	// No repository data, MCP servers, credentials or user configuration.
	root := t.TempDir()
	home := filepath.Join(root, "home")
	workspace := filepath.Join(root, "workspace")
	for _, dir := range []string{home, workspace} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	config := []byte(`{"$schema":"https://opencode.ai/config.json","model":{"providerID":"opencode","model":"big-pickle"}}`)
	if err := os.WriteFile(filepath.Join(workspace, "opencode.json"), config, 0600); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(root, "opencode.stderr")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = logFile.Close()
		if t.Failed() {
			f, err := os.Open(logPath)
			if err != nil { return }
			defer f.Close()
			info, err := f.Stat()
			if err != nil { return }
			offset := info.Size()-4096
			if offset < 0 { offset=0 }
			buf:=make([]byte, info.Size()-offset)
			n,_:=f.ReadAt(buf,offset)
			t.Logf("OpenCode stderr tail: %q",buf[:n])
		}
	}()
	cmd := exec.Command(binary, "acp")
	cmd.Dir = workspace
	cmd.Stderr = logFile
	cmd.Env = []string{
		"HOME="+home,
		"XDG_CONFIG_HOME="+filepath.Join(home,".config"),
		"XDG_DATA_HOME="+filepath.Join(home,".local","share"),
		"XDG_STATE_HOME="+filepath.Join(home,".local","state"),
		"XDG_CACHE_HOME="+filepath.Join(home,".cache"),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0",
	}
	for _, key := range []string{"PATH","LANG","USER","TMPDIR"} {
		if value, ok := os.LookupEnv(key); ok { cmd.Env=append(cmd.Env,key+"="+value) }
	}
	initCtx, stopInit := context.WithTimeout(ctx, 90*time.Second)
	r, err := native.Start(initCtx, "opencode", cmd)
	stopInit()
	if err != nil {
		t.Fatalf("start native OpenCode ACP: %v", err)
	}
	defer r.Close()
	t.Logf("one native OpenCode ACP subprocess started (PID %d)", cmd.Process.Pid)

	cfg := DefaultConfig()
	cfg.Storage = filepath.Join(root, "jetstream")
	cfg.Workers = 1 // prompts must release the worker before the model completes
	cfg.HealthInterval = 0
	cfg.RetryDelay = time.Second
	cfg.TaskPollInterval = time.Second
	b, err := openWithAdapters(ctx, cfg, map[string]execution.Adapter{"acp":r})
	if err != nil { t.Fatal(err) }
	defer b.Close()

	type actor struct{ id, marker, session, target string }
	actors := []actor{{id:"lead"},{id:"expert"},{id:"critic"}}
	targets := map[string]bool{}
	for i := range actors {
		a:=&actors[i]
		var token [8]byte
		if _,err:=rand.Read(token[:]);err!=nil{t.Fatal(err)}
		a.marker="ACP-"+hex.EncodeToString(token[:])
		setup,stop:=context.WithTimeout(ctx,60*time.Second)
		target,err:=r.NewSession(setup,workspace,execution.Metadata{Name:a.id,Description:"synthetic live ACP test"})
		stop()
		if err!=nil{t.Fatalf("new session %s: %v",a.id,err)}
		if targets[target]{t.Fatalf("reused session target %s",target)}
		targets[target]=true
		a.target=target
		registered,err:=b.register(ctx,a.id,"acp",target)
		if err!=nil||registered.Protocol!="acp"||len(registered.Card)!=0||registered.Endpoint!=target{
			t.Fatalf("register %s: %+v %v",a.id,registered,err)
		}
	}
	if found,err:=b.Agents("","");err!=nil||len(found)!=3{t.Fatalf("registry: %+v %v",found,err)}

	// Submit all three before waiting. The second round never repeats the
	// marker: recovering it requires the correct session's conversation.
	for round:=1;round<=2;round++{
		deliveries:=make([]Delivery,len(actors))
		for i,a:=range actors{
			prompt:="Without tools, repeat the exact marker I asked you to remember earlier in this conversation. Reply only with that marker."
			key:="recall-"+a.id
			if round==1{
				prompt="Remember this exact marker for the next turn: "+a.marker+". Without tools, reply only with the marker."
				key="remember-"+a.id
			}
			d,err:=b.Send(ctx,a.id,prompt,key)
			if err!=nil{t.Fatalf("send %s: %v",a.id,err)}
			deliveries[i]=d
		}
		for i,d:=range deliveries{
			a:=&actors[i]
			got,err:=b.WaitDelivery(ctx,d.ID)
			if err!=nil||got.State!="completed"{
				t.Fatalf("round %d %s: state=%s detail=%q result=%.1000s err=%v",round,a.id,got.State,got.Detail,got.Result,err)
			}
			if got.Protocol!="acp"||got.Endpoint!=a.target||got.ContextID==""||got.TaskID!=d.ID{
				t.Fatalf("wrong execution binding for %s: %+v",a.id,got)
			}
			if round==1{a.session=got.ContextID}else if got.ContextID!=a.session{t.Fatalf("session changed for %s",a.id)}
			var result struct{Text string `json:"text"`}
			if err:=json.Unmarshal(got.Result,&result);err!=nil{t.Fatal(err)}
			if !strings.Contains(result.Text,a.marker){
				t.Fatalf("round %d %s forgot its marker: %.1000q",round,a.id,result.Text)
			}
			for j,other:=range actors{
				if i!=j&&strings.Contains(result.Text,other.marker){
					t.Fatalf("round %d %s leaked another session's marker",round,a.id)
				}
			}
			t.Logf("round %d %s completed in session %s",round,a.id,a.session)
		}
	}
	t.Log("PASS: three isolated conversations in one OpenCode ACP process; six native turns, no A2A gateways")
}
