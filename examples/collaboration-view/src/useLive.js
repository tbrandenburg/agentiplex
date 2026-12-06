import { useEffect, useState } from 'react';
import { normalizeSnapshot } from './model.mjs';

// Events wake a bounded snapshot refresh; the snapshot, not an event or
// guessed caller, is the source of truth for the graph. The native browser
// EventSource reconnects with Last-Event-ID on retryable disconnects. Explicit
// reopening handles terminal HTTP errors; polling heals gaps.
export function useLive(enabled) {
  const [view,setView] = useState({ snapshot:null, status:'Connecting', stream:'Connecting', updated:null });
  useEffect(()=>{
    if (!enabled) return;
    let stopped=false, busy=false;
    const controller=new AbortController();
    setView({snapshot:null,status:'Connecting',stream:'Connecting',updated:null});
    async function refresh() {
      if (busy || stopped) return;
      busy=true;
      try {
        const response=await fetch('/api/v1/dashboard', {
          cache:'no-store', credentials:'omit',
          signal:AbortSignal.any([controller.signal,AbortSignal.timeout(4000)]),
        });
        if (!response.ok) throw new Error('Dashboard HTTP '+response.status);
        const snapshot=normalizeSnapshot(await response.json());
        if (!stopped) setView(v=>({...v,snapshot,status:'Snapshot current',updated:new Date()}));
      } catch {
        if (!stopped) setView(v=>({...v,status:v.snapshot?'Snapshot stale':'Daemon unavailable'}));
      } finally { busy=false; }
    }
    let source,retryTimer;
    function connect() {
      if(stopped)return;
      const stream=new EventSource('/api/v1/events/stream');
      source=stream;
      stream.onopen=()=>{if(!stopped && source===stream){setView(v=>({...v,stream:'SSE connected'}));void refresh();}};
      stream.onmessage=()=>{if(!stopped && source===stream)void refresh();};
      stream.onerror=()=>{
        if(stopped || source!==stream)return;
        setView(v=>({...v,stream:'SSE reconnecting'}));
        // A non-SSE HTTP error from the proxy can terminate native
        // EventSource retries permanently. Reopen only when CLOSED; otherwise
        // let the browser reconnect with Last-Event-ID. A new stream may replay
        // retained notifications, which only trigger authoritative snapshots.
        if(stream.readyState===EventSource.CLOSED){
          stream.close();
          source=undefined;
          retryTimer=setTimeout(connect,1000);
        }
      };
    }
    connect();
    void refresh();
    const timer=setInterval(refresh,2000);
    return ()=>{stopped=true;controller.abort();clearInterval(timer);clearTimeout(retryTimer);source?.close();};
  },[enabled]);
  return view;
}
