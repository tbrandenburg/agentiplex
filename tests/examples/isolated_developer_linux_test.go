//go:build linux

package examples_test

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tbrandenburg/agentiplex/core"
)

// Disposable diagnostic, not a replacement for the real team acceptance.
func TestIsolatedDeveloperNote(t *testing.T) {
	if os.Getenv("AGENTIPLEX_ISOLATED_DEVELOPER")!="1" { t.Skip("disposable real inference diagnostic") }
	l:=newLiveTeam(t,"repository-team")
	t.Cleanup(func(){_ = os.RemoveAll(l.run)})
	defer l.reportFailure("repository","isolated-developer-note")
	ws:=filepath.Join(l.run,"workspace")
	config:=filepath.Join(ws,"opencode.json")
	writeTeamFile(t,config,string(l.read("opencode.json")))
	l.configureModel(config)
	u,err:=url.Parse(l.api);if err!=nil { t.Fatal(err) }
	proxy,trace:=startNoteTrace(u)
	t.Cleanup(proxy.Close)
	l.noteTrace=trace
	defer func(){t.Logf("Isolated developer wire evidence: %v",trace.snapshot())}()
	raw,err:=os.ReadFile(config);if err!=nil { t.Fatal(err) }
	var native map[string]any
	if err=json.Unmarshal(raw,&native);err!=nil { t.Fatal(err) }
	native["mcp"].(map[string]any)["servers"].(map[string]any)["agentiplex"].(map[string]any)["url"]=proxy.URL+"/mcp"
	raw,err=json.MarshalIndent(native,"","  ");if err!=nil { t.Fatal(err) }
	writeTeamFile(t,config,string(raw)+"\n")
	base:=initTeamFixture(t,ws)
	l.startDaemon()
	l.gateway("developer","Repository implementation and repair",ws,"danger-full-access","writer","19083","5m","--system-prompt-file",filepath.Join(l.example,"roles","developer.md"))
	teamCLI[json.RawMessage](l,"register","developer","http://127.0.0.1:19083")
	l.checkRoster(map[string]bool{"developer":true})
	objective:=strings.TrimRight(string(l.read("objective.md")),"\n")
	initial:=teamCLI[teamState](l,"state","put","repository","objective",objective,"--revision","0")
	if initial.Value!=objective||initial.Revision==0 { t.Fatal("objective publication failed") }
	send:=func(prompt,key string) teamDelivery {
		t.Helper()
		d:=teamCLI[teamDelivery](l,"send","developer",prompt,"--idempotency-key",key)
		out,err:=l.observeCommand(l.root,6*time.Minute,l.env,filepath.Join(l.run,"agentiplex"),"--server",l.api,"messages","wait",d.ID,"--json")
		if err!=nil { t.Fatalf("isolated developer wait failed: %v",err) }
		var result teamDelivery
		if err=json.Unmarshal(out,&result);err!=nil||result.ID!=d.ID||result.State!="completed"||!result.hasResult() { t.Fatal("isolated developer delivery did not complete",err) }
		t.Logf("Isolated completed developer delivery %s; result bytes=%d",result.ID,len(result.Result))
		return result
	}
	notes:=func() []core.Note {
		t.Helper()
		var all []core.Note
		if err:=l.get(l.api+"/api/v1/notes/repository",&all);err!=nil { t.Fatal(err) }
		var own []core.Note
		for _,n:=range all { if n.Topic=="developer" { own=append(own,n) } }
		return own
	}
	send("Inspect the original README.md against the shared objective, without editing anything yet. Read repository/objective, then use agentiplex_note with namespace repository, topic developer, and text containing the exact marker ISOLATED_NOTE_OK plus the broken link you observed. Return after receiving the successful note receipt.","isolated-note")
	first:=notes()
	marker:=false
	for _,n:=range first { if strings.Contains(n.Text,"ISOLATED_NOTE_OK")&&strings.Contains(n.Text,"docs/missing.md") { marker=true } }
	evidence:=trace.snapshot()
	t.Logf("Stage 1 direct note evidence: %v; stored developer notes=%d marker=%t",evidence,len(first),marker)
	if evidence["discovery:note-advertised"]==0 { t.Fatal("did not observe MCP note tool discovery") }
	if evidence["developer:success"]==0||!marker { t.Fatal("direct note task did not persist its required evidence") }
	if mustTeamGit(t,ws,"status","--porcelain")!="" { t.Fatal("inspection task modified repository") }
	t.Log("PASS: actual Kilo-backed developer discovered the note tool and persisted its own direct note")
	send(objective+"\nImplement the requested README link repair and report actual evidence according to your existing role.","isolated-repair")
	second:=notes()
	known:=map[string]bool{}
	for _,n:=range first { known[n.Key]=true }
	fresh:=false
	for _,n:=range second { if !known[n.Key]&&strings.TrimSpace(n.Text)!="" { fresh=true } }
	evidence=trace.snapshot()
	t.Logf("Stage 2 ordinary repair evidence: %v; stored developer notes=%d fresh=%t",evidence,len(second),fresh)
	if err:=verifyTeamWorkspace(ws,base,"docs");err!=nil { t.Fatal("ordinary repair verification:",err) }
	if !fresh||evidence["developer:success"]<2 { t.Fatal("ordinary repair completed without a fresh persisted developer note") }
	t.Log("PASS: ordinary repair, independently verified patch and fresh persisted evidence")
}
