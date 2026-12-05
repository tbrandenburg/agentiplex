//go:build linux

package examples_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// Synthetic repository CI only. Observe note calls on the existing MCP wire
// without executing tools, logging prompts/arguments, or altering responses.
// Trusted-local MCP has no authenticated actor: the topic is not a caller ID.
type noteTrace struct {
	mu sync.Mutex
	counts map[string]int
}

func (n *noteTrace) add(topic, outcome string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.counts[topic+":"+outcome]++
}

func (n *noteTrace) snapshot() map[string]int {
	if n==nil { return nil }
	n.mu.Lock()
	defer n.mu.Unlock()
	out:=make(map[string]int,len(n.counts))
	for k,v:=range n.counts { out[k]=v }
	return out
}

type traceBody struct { io.Reader; io.Closer }

func tracePrefix(body io.ReadCloser, limit int64) ([]byte,io.ReadCloser,error) {
	raw,err:=io.ReadAll(io.LimitReader(body,limit))
	return raw,traceBody{io.MultiReader(bytes.NewReader(raw),body),body},err
}

func startNoteTrace(upstream *url.URL) (*httptest.Server,*noteTrace) {
	trace:=&noteTrace{counts:map[string]int{}}
	server:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		proxy:=httputil.NewSingleHostReverseProxy(upstream)
		if r.Method==http.MethodPost && r.URL.Path=="/mcp" && r.Body!=nil {
			raw,body,err:=tracePrefix(r.Body,(512<<10)+1)
			r.Body=body
			var call struct {
				Method string
				Params struct {
					Name string
					Arguments struct { Namespace,Topic string }
				}
			}
			if err==nil && len(raw)<=512<<10 && json.Unmarshal(raw,&call)==nil {
				if call.Method=="tools/list" {
					trace.add("discovery","attempt")
					proxy.ModifyResponse=func(resp *http.Response)error{
						if resp.StatusCode!=http.StatusOK {
							trace.add("discovery","http-error");return nil
						}
						if !strings.HasPrefix(resp.Header.Get("Content-Type"),"application/json") {
							trace.add("discovery","unclassified-response");return nil
						}
						raw,body,err:=tracePrefix(resp.Body,(256<<10)+1)
						resp.Body=body
						var reply struct {
							Result *struct { Tools []struct { Name string } }
						}
						if err!=nil || len(raw)>256<<10 || json.Unmarshal(raw,&reply)!=nil || reply.Result==nil {
							trace.add("discovery","unclassified-response");return nil
						}
						trace.add("discovery","success")
						found:=false
						for _,tool:=range reply.Result.Tools {
							if tool.Name=="note" { found=true }
						}
						if found { trace.add("discovery","note-advertised") } else { trace.add("discovery","note-absent") }
						return nil
					}
				}
				if call.Method=="tools/call" {
					switch call.Params.Name {
					case "get_state","read_notes","list_state","put_state","ask","get_delivery","discover_agents":
						trace.add("tool-"+call.Params.Name,"attempt")
					}
				}
			}
			if err==nil && len(raw)<=512<<10 && json.Unmarshal(raw,&call)==nil && call.Method=="tools/call" && call.Params.Name=="note" {
				topic:="other"
				if call.Params.Arguments.Namespace=="repository" {
					switch call.Params.Arguments.Topic {
					case "pm","developer","tester","quality","architect": topic=call.Params.Arguments.Topic
					}
				}
				trace.add(topic,"attempt")
				proxy.ModifyResponse=func(resp *http.Response)error{
					if resp.StatusCode!=http.StatusOK {
						trace.add(topic,"http-error");return nil
					}
					if !strings.HasPrefix(resp.Header.Get("Content-Type"),"application/json") {
						trace.add(topic,"unclassified-response");return nil
					}
					raw,body,err:=tracePrefix(resp.Body,(256<<10)+1)
					resp.Body=body
					var reply struct {
						Error json.RawMessage
						Result *struct { IsError bool }
					}
					switch {
					case err!=nil || len(raw)>256<<10 || json.Unmarshal(raw,&reply)!=nil:
						trace.add(topic,"unclassified-response")
					case (len(reply.Error)>0 && string(reply.Error)!="null") || (reply.Result!=nil && reply.Result.IsError):
						trace.add(topic,"tool-error")
					case reply.Result!=nil:
						trace.add(topic,"success")
					default:
						trace.add(topic,"unclassified-response")
					}
					return nil
				}
				proxy.ErrorHandler=func(w http.ResponseWriter,_ *http.Request,_ error){
					trace.add(topic,"transport-error")
					http.Error(w,"Bad Gateway",http.StatusBadGateway)
				}
			}
		}
		proxy.ServeHTTP(w,r)
	}))
	return server,trace
}

func TestNoteTracePreservesWire(t *testing.T) {
	const payload = "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/call\",\"params\":{\"name\":\"note\",\"arguments\":{\"namespace\":\"repository\",\"topic\":\"developer\",\"text\":\"synthetic private marker\"}}}"
	replies:=[]string{
		"{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"content\":[{\"text\":\"synthetic private marker\"}]}}",
		"{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"isError\":true}}",
		"{\"jsonrpc\":\"2.0\",\"id\":1,\"error\":{\"code\":-32602,\"message\":\"invalid arguments\"}}",
	}
	for i,reply:=range replies {
		upstream:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
			raw,err:=io.ReadAll(r.Body)
			if err!=nil || string(raw)!=payload { t.Error("request changed") }
			w.Header().Set("Content-Type","application/json")
			_,_=io.WriteString(w,reply)
		}))
		u,err:=url.Parse(upstream.URL);if err!=nil { t.Fatal(err) }
		proxy,trace:=startNoteTrace(u)
		resp,err:=http.Post(proxy.URL+"/mcp","application/json",strings.NewReader(payload))
		if err!=nil { t.Fatal(err) }
		raw,err:=io.ReadAll(resp.Body);resp.Body.Close()
		proxy.Close();upstream.Close()
		if err!=nil || resp.StatusCode!=200 || string(raw)!=reply { t.Fatal("response changed",err) }
		want:="developer:success";if i>0 { want="developer:tool-error" }
		counts:=trace.snapshot()
		if len(counts)!=2 || counts["developer:attempt"]!=1 || counts[want]!=1 { t.Fatalf("unexpected note trace %v",counts) }
	}
}
