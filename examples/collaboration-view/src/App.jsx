import { useEffect, useMemo, useState } from 'react';
import { Background, Controls, Handle, MarkerType, Position, ReactFlow } from '@xyflow/react';
import { project, timeline } from './model.mjs';
import { frames, replaySnapshot } from './replay.mjs';
import { useLive } from './useLive.js';

const colors={idle:'#475569',success:'#74ddc6',active:'#8eb8ff',queued:'#f3b95f',attention:'#ff8e8e'};
const empty={agents:[],collections:[],deliveries:[],events:[]};
function Hub({data}) {
  return <div className={'hub '+(data.restarting?'restarting':'')}>
    <Handle type="source" position={Position.Left} id="left" isConnectable={false}/>
    <Handle type="source" position={Position.Right} id="right" isConnectable={false}/>
    <span className="eyebrow">COLLABORATION CORE</span>
    <strong>Agentiplex</strong>
    <span>Discovery · Delivery · State</span>
    <div className="storage">NATS JetStream · durable storage</div>
    {data.restarting && <small>Illustrative restart</small>}
  </div>;
}
function Target({data}) {
  const {target,side}=data;
  const {agent,counts,tone}=target;
  return <div className={'agent-card '+tone}>
    <Handle type="target" position={side==='left'?Position.Right:Position.Left} isConnectable={false}/>
    <div className="node-top"><span className={'protocol '+(agent?.protocol==='A2A'?'a2a':'neutral')}>{agent?.protocol || target.type}</span>
      <span className="state-dot" style={{background:colors[tone]}}/></div>
    <strong title={target.label}>{target.label}</strong>
    <small title={agent?.skills}>{agent?.skills || (target.type==='pool'?'Awaiting assignment':target.type)}</small>
    <div className="observed">{agent?.reachability ? 'Last observation: '+agent.reachability : agent ? 'Reachability not reported' : 'Delivery target'}</div>
    <div className="node-counts">{counts.active} active · {counts.queued} queued · {counts.success} done{counts.attention?' · '+counts.attention+' attention':''}</div>
  </div>;
}
const nodeTypes={hub:Hub,target:Target};

function graph(snapshot,animate,restarting) {
  const targets=project(snapshot);
  const rows=Math.max(1,Math.ceil(targets.length/2));
  const nodes=[{id:'hub',type:'hub',position:{x:335,y:(rows-1)*168/2+12},data:{restarting},draggable:false,selectable:false}];
  const edges=[];
  targets.forEach((target,i)=>{
    const side=i%2===0?'left':'right';
    nodes.push({id:target.key,type:'target',position:{x:side==='left'?0:682,y:Math.floor(i/2)*168},data:{target,side},draggable:false});
    if (target.records.length) {
      const color=colors[target.tone];
      edges.push({id:'delivery:'+target.key,source:'hub',sourceHandle:side,target:target.key,
        type:'smoothstep',animated:animate && (target.counts.active>0 || target.counts.queued>0),
        style:{stroke:color,strokeWidth:2.5,strokeDasharray:target.tone==='queued'?'5 5':undefined},
        markerEnd:{type:MarkerType.ArrowClosed,color},
        label:target.records.length+' '+(target.records.length===1?'delivery':'deliveries'),
        labelStyle:{fill:'#e6edf3',fontSize:12},labelBgStyle:{fill:'#0d1117',fillOpacity:0.92},
        labelBgPadding:[5,4],labelBgBorderRadius:5});
    }
  });
  return {nodes,edges};
}
function Graph({snapshot,animate,restarting}) {
  const {nodes,edges}=useMemo(()=>graph(snapshot,animate,restarting),[snapshot,animate,restarting]);
  // Refit on a changed roster, not on each event.
  const key=nodes.map(n=>n.id).join('|');
  return <ReactFlow key={key} nodes={nodes} edges={edges} nodeTypes={nodeTypes}
    colorMode="dark" nodesDraggable={false} nodesConnectable={false} edgesReconnectable={false}
    elementsSelectable={false} deleteKeyCode={null}
    fitView fitViewOptions={{padding:.22}} minZoom={.12} maxZoom={1.6}>
    <Background color="#29404e" gap={24} size={1}/>
    <Controls showInteractive={false}/>
  </ReactFlow>;
}

export default function App() {
  const [mode,setMode]=useState('replay');
  const [step,setStep]=useState(0);
  const [playing,setPlaying]=useState(false);
  const [presentation,setPresentation]=useState(false);
  const live=useLive(mode==='live');
  const replay=useMemo(()=>replaySnapshot(step),[step]);
  const snapshot=mode==='replay'?replay:(live.snapshot||empty);
  const frame=frames[step];
  const counts=project(snapshot).reduce((a,t)=>({active:a.active+t.counts.active,queued:a.queued+t.counts.queued,
    success:a.success+t.counts.success,attention:a.attention+t.counts.attention}),{active:0,queued:0,success:0,attention:0});
  useEffect(()=>{
    if(!playing || mode!=='replay') return;
    if(step===frames.length-1){setPlaying(false);return;}
    const timer=setTimeout(()=>setStep(s=>Math.min(s+1,frames.length-1)),5500);
    return ()=>clearTimeout(timer);
  },[playing,step,mode]);
  useEffect(()=>{
    const exit=e=>{if(e.key==='Escape')setPresentation(false);};
    window.addEventListener('keydown',exit);
    return ()=>window.removeEventListener('keydown',exit);
  },[]);
  const switchMode=next=>{setPlaying(false);setMode(next);};
  return <main className={presentation?'presentation':''}>
    <header className="header"><div className="brand"><div className="brand-mark" aria-hidden="true">⬡</div>
      <div><h1>Agentiplex<span> / Collaboration</span></h1><p>The communication layer for autonomous AI agent teams.</p></div></div>
      <div className="header-actions">
        <div className="switch" aria-label="Data source">
          <button aria-pressed={mode==='replay'} onClick={()=>switchMode('replay')}>Illustrative replay</button>
          <button aria-pressed={mode==='live'} onClick={()=>switchMode('live')}>Live local demo</button>
        </div>
        <button onClick={()=>setPresentation(v=>!v)}>{presentation?'Exit presentation':'Presentation'}</button>
      </div>
    </header>
    <section className="intro" aria-live="polite">
      <div><div className="eyebrow">{mode==='replay'?'ILLUSTRATIVE SCENARIO · NOT LIVE TELEMETRY':'READ-ONLY · TRUSTED-LOCAL DEMO'}</div>
      <h2>{mode==='replay'?frame.title:'Observed collaboration'}</h2>
      <p>{mode==='replay'?frame.caption:'Bounded dashboard snapshots, refreshed by SSE and polling. No inferred sender or online status.'}</p></div>
      <div className="status">{mode==='replay'?('Scene '+(step+1)+' / '+frames.length):live.status}
        {mode==='live' && <small>{live.stream}{live.updated?' · '+live.updated.toLocaleTimeString():''}</small>}</div>
    </section>
    <section className="metrics" aria-label="Visible delivery records">
      {[['Registered agents',snapshot.agents.length,'neutral'],['Active',counts.active,'active'],
        ['Queued',counts.queued,'queued'],['Completed',counts.success,'success'],
        ['Needs attention',counts.attention,'attention']].map(([label,n,tone])=>
        <div key={label} className={'metric '+tone}><small>{label}</small><strong>{n}</strong></div>)}
    </section>
    <section className="workspace">
      <div className="network panel"><div className="panel-title"><h3>Agent network</h3><span>Delivery projection · not a workflow</span></div>
        <div className="graph"><Graph snapshot={snapshot} animate={mode==='live'?live.status==='Snapshot current':playing}
          restarting={mode==='replay'&&frame.restarting}/></div>
        <div className="legend"><span>Edges: stored deliveries to recipients</span>
          {Object.entries(colors).filter(([k])=>k!=='idle').map(([k,c])=><span key={k}><i style={{background:c}}/>{k}</span>)}</div>
      </div>
      <aside className="panel activity"><div className="panel-title"><h3>Event timeline</h3><span>{mode==='replay'?'Scripted scenes':'Recent retained events'}</span></div>
        <ol>{timeline(snapshot.events).map(e=><li key={e.sequence}>
          <div><span className="sequence">#{e.sequence}</span><strong>{e.kind}</strong></div>
          <small title={e.id}>{e.id}{e.state?' · '+e.state:''}</small>
          {e.at&&<time dateTime={e.at}>{new Date(e.at).toLocaleTimeString()}</time>}
        </li>)}</ol>
        {!snapshot.events.length&&<p className="muted">{mode==='live'?'No retained events available. Start the engineering-team demo.':'No events.'}</p>}
      </aside>
    </section>
    {mode==='replay' && <section className="transport" aria-label="Replay controls">
      <button onClick={()=>{setPlaying(false);setStep(0);}}>Restart</button>
      <button className="primary" onClick={()=>{if(step===frames.length-1)setStep(0);setPlaying(v=>!v);}}>{playing?'Pause':'Play story'}</button>
      <input type="range" min="0" max={frames.length-1} value={step} aria-label="Replay scene"
        onChange={e=>{setPlaying(false);setStep(Number(e.target.value));}}/>
      <span>{step+1} / {frames.length}</span>
    </section>}
    <footer><span>Bring your own agents. Build your own organization.</span>
      <a href="https://github.com/tbrandenburg/agentiplex">Open source · GitHub</a></footer>
  </main>;
}
