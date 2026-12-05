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
	initTeamFixture(t,ws)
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
		t.Logf("Isolated completed %s delivery %s; result bytes=%d",target,result.ID,len(result.Result))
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
	// Bounded synthetic transcript: only the operator/peer task text, final
	// response artifact and durable note text. Never export reasoning, tool
	// inputs/outputs, runtime files, environment or raw provider payloads.
	dump:=func(label string,d teamDelivery) {
		t.Helper()
		var result struct {
			Artifacts []struct { Name string; Parts []struct { Text string } }
			Parts []struct { Text string }
			Status struct { Message struct { Parts []struct { Text string } } }
		}
		if err:=json.Unmarshal(d.Result,&result);err!=nil { t.Fatal("cannot read synthetic response shape",err) }
		var text []string
		for _,p:=range result.Parts { text=append(text,p.Text) }
		for _,p:=range result.Status.Message.Parts { text=append(text,p.Text) }
		for _,a:=range result.Artifacts {
			if a.Name!="response" { continue }
			for _,p:=range a.Parts { text=append(text,p.Text) }
		}
		t.Logf("%s target=%s id=%s state=%s request=%q response=%q",label,d.Target,d.ID,d.State,boundedDiagnostic(d.Text,4096),boundedDiagnostic(strings.Join(text,"\n"),8192))
	}
	allNotes:=func(label string) {
		t.Helper()
		var all []core.Note
		if err:=l.get(l.api+"/api/v1/notes/repository",&all);err!=nil { t.Fatal(err) }
		for _,n:=range all { t.Logf("%s note topic=%s key=%s at=%s text=%q",label,n.Topic,n.Key,n.At,boundedDiagnostic(n.Text,4096)) }
	}
	root:=send("pm","Delegate a read-only inspection of the original README to developer using one bounded agentiplex_ask. Ask developer to read the shared objective and publish a developer note containing ISOLATED_NOTE_OK and the actual broken link. Inspect the returned evidence and the stored note. Do not repair the file yet; no reviewer is available in this diagnostic. Record your own PM note and return.","delegated-note")
	dump("PM result",root)
	var deliveries []teamDelivery
	if err:=l.get(l.api+"/api/v1/deliveries?limit=100",&deliveries);err!=nil { t.Fatal(err) }
	var worker teamDelivery
	for _,d:=range deliveries {
		if d.Target!="developer" { continue }
		actual:=teamCLI[teamDelivery](l,"messages","status",d.ID)
		dump("Delegated worker result",actual)
		if actual.State=="completed"&&actual.hasResult() { worker=actual }
	}
	if worker.ID=="" { t.Fatal("no completed PM-delegated developer delivery") }
	first:=notes()
	evidence:=trace.snapshot()
	t.Logf("Stage 1 PM-delegated note: %v; stored developer notes=%d",evidence,len(first))
	allNotes("After delegation")
	if mustTeamGit(t,ws,"status","--porcelain")!="" { t.Fatal("inspection task modified repository") }
	// New, explicitly read-only synthetic activation with its own idempotency
	// key. Not a replay or recovery of previously admitted engineering work.
	control:=send("developer",worker.Text,"direct-identical-note-control")
	dump("Identical direct worker control",control)
	second:=notes()
	evidence=trace.snapshot()
	t.Logf("Stage 2 identical direct note with both gateways live: %v; stored developer notes=%d",evidence,len(second))
	allNotes("After identical direct control")
	if mustTeamGit(t,ws,"status","--porcelain")!="" { t.Fatal("direct inspection modified repository") }
	known:=map[string]bool{}
	for _,n:=range first { known[n.Key]=true }
	fresh:=false
	for _,n:=range second { if !known[n.Key]&&strings.Contains(n.Text,"ISOLATED_NOTE_OK")&&strings.Contains(n.Text,"docs/missing.md") { fresh=true } }
	t.Logf("Control evidence: delegatedNotes=%d directFreshMarker=%t",len(first),fresh)
	// Third, independent control with explicit operator phrasing, while the
	// same two gateway processes stay alive. Compare with the original
	// successful single-developer experiment.
	third:=send("developer","Inspect the original README.md against the shared objective, without editing anything yet. Read repository/objective, then use agentiplex_note with namespace repository, topic developer, and text containing the exact marker DIRECT_NOTE_CONTROL plus the broken link you observed. Return after receiving the successful note receipt.","direct-explicit-note-control")
	dump("Explicit direct worker control",third)
	allNotes("After explicit direct control")
	finalNotes:=notes()
	explicit:=false
	for _,n:=range finalNotes { if strings.Contains(n.Text,"DIRECT_NOTE_CONTROL")&&strings.Contains(n.Text,"docs/missing.md") { explicit=true } }
	t.Logf("Stage 3 explicit direct note with both gateways live: %v; stored developer notes=%d marker=%t",trace.snapshot(),len(finalNotes),explicit)
	if mustTeamGit(t,ws,"status","--porcelain")!="" { t.Fatal("control modified repository") }
	if len(first)==0||!fresh||!explicit { t.Fatal("one or more note paths omitted required developer evidence; inspect bounded synthetic transcript") }
	t.Log("PASS: all three note paths persisted evidence")
}
