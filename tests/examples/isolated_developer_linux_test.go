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
	l.gateway("pm","Engineering coordinator",ws,"read","coordinator","19081","10m","--system-prompt-file",filepath.Join(l.example,"roles","pm.md"))
	teamCLI[json.RawMessage](l,"register","pm","http://127.0.0.1:19081")
	l.checkRoster(map[string]bool{"developer":true,"pm":true})
	objective:=strings.TrimRight(string(l.read("objective.md")),"\n")
	initial:=teamCLI[teamState](l,"state","put","repository","objective",objective,"--revision","0")
	if initial.Value!=objective||initial.Revision==0 { t.Fatal("objective publication failed") }
	send:=func(target,prompt,key string) teamDelivery {
		t.Helper()
		d:=teamCLI[teamDelivery](l,"send",target,prompt,"--idempotency-key",key)
		out,err:=l.observeCommand(l.root,11*time.Minute,l.env,filepath.Join(l.run,"agentiplex"),"--server",l.api,"messages","wait",d.ID,"--json")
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
	// First activation is a genuine PM ask; the observer never writes a note
	// or calls a worker on the PM's behalf. Preserve the native role/policy.
	root:=send("pm","Delegate a read-only inspection of the original README to developer using one bounded agentiplex_ask. Ask developer to read the shared objective and publish a developer note containing ISOLATED_NOTE_OK and the actual broken link. Inspect the returned evidence and the stored note. Do not repair the file yet; no reviewer is available in this diagnostic. Record your own PM note and return.","delegated-note")
	first:=notes()
	marker:=false
	for _,n:=range first { if strings.Contains(n.Text,"ISOLATED_NOTE_OK")&&strings.Contains(n.Text,"docs/missing.md") { marker=true } }
	evidence:=trace.snapshot()
	t.Logf("Stage 1 PM-delegated note: %v; stored developer notes=%d marker=%t",evidence,len(first),marker)
	checkDelegation:=func(root teamDelivery) {
		t.Helper()
		var deliveries []teamDelivery
		if err:=l.get(l.api+"/api/v1/deliveries?limit=100",&deliveries);err!=nil { t.Fatal(err) }
		found:=false
		for _,d:=range deliveries {
			if d.ID==root.ID||d.Target!="developer" { continue }
			actual:=teamCLI[teamDelivery](l,"messages","status",d.ID)
			t.Logf("Worker delivery %s state=%s resultBytes=%d requestNamesNote=%t requestNamesTopic=%t",actual.ID,actual.State,len(actual.Result),strings.Contains(actual.Text,"agentiplex_note"),strings.Contains(actual.Text,"developer"))
			if actual.State=="completed"&&actual.hasResult() { found=true }
		}
		if !found { t.Fatal("no completed PM-delegated developer delivery") }
	}
	checkDelegation(root)
	if evidence["discovery:note-advertised"]==0 { t.Fatal("MCP note discovery not observed") }
	if evidence["developer:success"]==0||!marker { t.Fatal("delegated note task did not persist evidence") }
	if mustTeamGit(t,ws,"status","--porcelain")!="" { t.Fatal("inspection task modified repository") }
	t.Log("PASS: PM-delegated note task with persisted developer evidence")
	root=send("pm",objective+"\nDelegate the repair to developer and inspect the actual result and persisted owner note. No independent reviewer is available in this two-agent diagnostic; report that limitation rather than claim independent acceptance. Do not edit the repository yourself.","delegated-repair")
	second:=notes()
	known:=map[string]bool{}
	for _,n:=range first { known[n.Key]=true }
	fresh:=false
	for _,n:=range second { if !known[n.Key]&&strings.TrimSpace(n.Text)!="" { fresh=true } }
	evidence=trace.snapshot()
	t.Logf("Stage 2 PM-delegated repair: %v; stored developer notes=%d fresh=%t",evidence,len(second),fresh)
	checkDelegation(root)
	if err:=verifyTeamWorkspace(ws,base,"docs");err!=nil { t.Fatal("ordinary repair verification:",err) }
	if !fresh||evidence["developer:success"]<2 { t.Fatal("delegated repair completed without fresh persisted developer evidence") }
	t.Log("PASS: PM-delegated repair, independently verified patch and fresh persisted evidence")
}
