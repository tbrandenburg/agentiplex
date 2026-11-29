package acp

import (
	"context"
	"errors"
	"strings"

	"github.com/tbrandenburg/agentiplex/internal/adapters/execution"
)

// Runtimes routes opaque runtime/session targets to configured local processes.
// The map is populated only during startup; it is not a management API.
type Runtimes map[string]*Runtime

var _ execution.Adapter = Runtimes(nil)

func (r Runtimes) runtime(target string) *Runtime {
	id,_,ok:=strings.Cut(target,"/")
	if !ok{return nil}
	return r[id]
}
func (r Runtimes) ResolveAgent(ctx context.Context,address string)(execution.AgentInfo,error){
	if rt:=r.runtime(address);rt!=nil{return rt.ResolveAgent(ctx,address)}
	return execution.AgentInfo{},errors.New("ACP runtime unavailable")
}
func (r Runtimes) CapacityKey(target string)string{return target}
func (r Runtimes) Submit(ctx context.Context,req execution.Request)(*execution.Result,error){
	if rt:=r.runtime(req.Target);rt!=nil{return rt.Submit(ctx,req)}
	return nil,errors.New("ACP runtime unavailable")
}
func (r Runtimes) Observe(ctx context.Context,ref execution.Ref)(*execution.Result,error){
	if rt:=r.runtime(ref.Target);rt!=nil{return rt.Observe(ctx,ref)}
	return nil,execution.ErrLost
}
func (r Runtimes) Close(){for _,rt:=range r{rt.Close()}}

func (r Runtimes) Block(target string){
	if rt:=r.runtime(target);rt!=nil{
		rt.mu.Lock()
		defer rt.mu.Unlock()
		if s:=rt.sessions[target];s!=nil{s.blocked=true}
	}
}
