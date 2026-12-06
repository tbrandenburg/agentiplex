import { useEffect, useState } from 'react';
import { normalizeSnapshot } from './model.mjs';

// Events wake a bounded snapshot refresh; the snapshot, not an event or
// guessed caller, is the source of truth for the graph. The native browser
// EventSource reconnects with Last-Event-ID. Polling heals gaps and reconnects.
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
    const source=new EventSource('/api/v1/events/stream');
    source.onopen=()=>{ if(!stopped){setView(v=>({...v,stream:'SSE connected'}));void refresh();} };
    source.onmessage=()=>{void refresh();};
    source.onerror=()=>{if(!stopped)setView(v=>({...v,stream:'SSE reconnecting'}));};
    void refresh();
    const timer=setInterval(refresh,2000);
    return ()=>{stopped=true;controller.abort();clearInterval(timer);source.close();};
  },[enabled]);
  return view;
}
