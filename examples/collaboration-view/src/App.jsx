import { useEffect, useMemo, useState } from 'react';
import { Background, BaseEdge, Controls, Handle, MarkerType, Position, ReactFlow, getStraightPath } from '@xyflow/react';
import { project, timeline } from './model.mjs';
import { frames, replaySnapshot, storyTitles } from './replay.mjs';
import { useLive } from './useLive.js';

const publicReplay=import.meta.env.PROD;
const colors={idle:'#475569',success:'#74ddc6',active:'#8eb8ff',queued:'#f3b95f',attention:'#ff8e8e'};
const empty={agents:[],collections:[],deliveries:[],events:[]};
function BrandMark({className=''}) {
  return <svg className={className} viewBox="0 0 100 112" aria-hidden="true">
    <path d="M50 4 96 31 96 59 50 86 4 59 4 31Z" fill="#74ddc6"/>
    <path d="M50 18 83 37 83 51 50 70 17 51 17 37Z" fill="#081c29"/>
    <path d="M4 62 50 89 96 62 96 75 50 102 4 75Z" fill="#28b9aa"/>
    <path d="M4 78 50 105 96 78 96 85 50 112 4 85Z" fill="#0b786f"/>
  </svg>;
}
function FilmCard({ending}) {
  return <section className={'film-card '+(ending?'closing':'opening')} aria-label={ending?'Closing title':'Opening title'}>
    <div className="film-card-inner">
      <BrandMark className="film-mark"/>
      <div className="film-kicker">OPEN SOURCE · SELF-HOSTED</div>
      <h2>{ending?'Bring your own agents.':'Agentiplex'}</h2>
      <p className="film-tagline">{ending?'Build your own organization.':'The communication layer for autonomous AI agent teams.'}</p>
      <div className="film-capabilities">{ending?'Durable messaging · Discovery · Shared state':'A2A  ·  ACP  ·  AHP  ·  MCP'}</div>
      {ending&&<p className="film-url">github.com/tbrandenburg/agentiplex</p>}
    </div>
    <div className="film-disclosure">Illustrative collaboration scenario · not live telemetry</div>
  </section>;
}
function MessageEdge(props) {
  const [path,x,y]=getStraightPath(props);
  const color=props.style?.stroke || colors.active;
  return <>
    <BaseEdge id={props.id} path={path} markerEnd={props.markerEnd}
      style={props.style} label={props.label} labelX={x} labelY={y}
      labelStyle={props.labelStyle} labelBgStyle={props.labelBgStyle}
      labelBgPadding={props.labelBgPadding} labelBgBorderRadius={props.labelBgBorderRadius}/>
    {props.data?.moving && <g className="message-particle" aria-hidden="true">
      <circle r="8" fill={color} opacity=".22"><animateMotion dur="1.5s" repeatCount="indefinite" path={path}/></circle>
      <circle r="4.3" fill="#e6edf3" stroke={color} strokeWidth="2"><animateMotion dur="1.5s" repeatCount="indefinite" path={path}/></circle>
      <circle r="3" fill={color}><animateMotion begin="-.65s" dur="1.5s" repeatCount="indefinite" path={path}/></circle>
    </g>}
  </>;
}
const edgeTypes={message:MessageEdge};
function Hub({data}) {
  return <div className={'hub '+(data.restarting?'restarting':'')}>
    {['left','right'].flatMap(side=>Array.from({length:data.rows},(_,row)=>
      <Handle key={side+'-'+row} type="source" position={side==='left'?Position.Left:Position.Right}
        id={side+'-'+row} style={{top:((row+1)/(data.rows+1)*100)+'%'}} isConnectable={false}/>))}
    <BrandMark className="hub-mark"/>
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
    <div className="node-top"><span className={'protocol '+(agent?.protocol==='A2A'?'a2a':'neutral')}>{agent?.protocol || (agent?.kind==='Simulated fixture'?'Simulated':target.type)}</span>
      <span className="state-dot" style={{background:colors[tone]}}/></div>
    <strong title={target.label}>{target.label}</strong>
    <small title={agent?.skills}>{agent?.skills || (target.type==='pool'?'Awaiting assignment':target.type)}</small>
    <div className="observed">{agent?.reachability==='illustrative'?'Registered · illustrative':agent?.reachability ? 'Last observation: '+agent.reachability : agent ? 'Reachability not reported' : 'Delivery target'}</div>
    <div className="node-counts">{counts.active} active · {counts.queued} queued · {counts.success} done{counts.attention?' · '+counts.attention+' attention':''}</div>
  </div>;
}
const nodeTypes={hub:Hub,target:Target};

function graph(snapshot,animate,restarting) {
  const targets=project(snapshot);
  const rows=Math.max(1,Math.ceil(targets.length/2));
  const nodes=[{id:'hub',type:'hub',position:{x:335,y:(rows-1)*168/2+69},origin:[0,.5],data:{restarting,rows},draggable:false,selectable:false}];
  const edges=[];
  targets.forEach((target,i)=>{
    const side=i%2===0?'left':'right';
    nodes.push({id:target.key,type:'target',position:{x:side==='left'?0:682,y:Math.floor(i/2)*168+69},origin:[0,.5],data:{target,side},draggable:false});
    if (target.records.length) {
      const color=colors[target.tone];
      edges.push({id:'delivery:'+target.key,source:'hub',sourceHandle:side+'-'+Math.floor(i/2),target:target.key,
        type:'message',data:{moving:animate && target.tone==='active'},
        style:{stroke:color,strokeWidth:target.tone==='active'?3.4:2.4,strokeDasharray:target.tone==='queued'?'5 5':undefined},
        markerEnd:{type:MarkerType.ArrowClosed,color},
        label:Object.values(target.counts).filter(Boolean).length===1
          ? target.records.length+' '+({success:'done',active:'active',queued:'queued',attention:'attention'}[target.tone])
          : target.records.length+' deliveries',
        labelStyle:{fill:'#e6edf3',fontSize:14,fontWeight:600},labelBgStyle:{fill:'#0d1117',fillOpacity:0.92},
        labelBgPadding:[5,4],labelBgBorderRadius:5});
    } else if(target.type==='agent'){
      edges.push({id:'registered:'+target.key,source:'hub',sourceHandle:side+'-'+Math.floor(i/2),target:target.key,
        type:'straight',style:{stroke:'#475569',strokeWidth:1.5,strokeDasharray:'3 6',opacity:.65}});
    }
  });
  return {nodes,edges};
}
function Graph({snapshot,animate,restarting,presentation}) {
  const {nodes,edges}=useMemo(()=>graph(snapshot,animate,restarting),[snapshot,animate,restarting]);
  // Refit on a changed roster, not on each event.
  const key=nodes.map(n=>n.id).join('|')+'|'+presentation;
  return <ReactFlow key={key} nodes={nodes} edges={edges} nodeTypes={nodeTypes} edgeTypes={edgeTypes}
    colorMode="dark" nodesDraggable={false} nodesConnectable={false} edgesReconnectable={false}
    elementsSelectable={false} deleteKeyCode={null}
    fitView fitViewOptions={{padding:publicReplay&&!presentation?'24px':.22,maxZoom:publicReplay&&!presentation ? 0.78 : presentation ? 1.17 : 1.04}} minZoom={.12} maxZoom={1.6}>
    <Background color="#29404e" gap={24} size={1}/>
    {!presentation&&<Controls showInteractive={false}/>}
  </ReactFlow>;
}

// The narrow public view uses the same projection, with readable cards instead
// of forcing a three-column network into a phone viewport. The map is optional.
function AgentOverview({snapshot,restarting}) {
  return <div className="agent-overview">
    <div className={'overview-core '+(restarting?'restarting':'')}>
      <BrandMark className="overview-mark"/>
      <div><strong>Agentiplex</strong><small>{restarting?'Illustrative restart · durable queue retained':'Discovery · Delivery · Shared state'}</small></div>
    </div>
    <div className="overview-grid">
      {project(snapshot).map(target=><div key={target.key} className={'overview-agent '+target.tone}>
        <div className="overview-agent-heading"><strong>{target.label}</strong><i style={{background:colors[target.tone]}}/></div>
        <span>{target.agent?.skills||target.type} · {target.agent?.protocol||target.type}</span>
        {target.agent?.reachability==='unreachable'&&<small className="overview-unreachable">Endpoint unreachable</small>}
        <div className="overview-counts">{target.counts.active} active · {target.counts.queued} queued · {target.counts.success} done</div>
      </div>)}
    </div>
  </div>;
}
export default function App() {
  const [mode,setMode]=useState('replay');
  const [step,setStep]=useState(0);
  const [playing,setPlaying]=useState(false);
  const [presentation,setPresentation]=useState(false);
  const [filmStage,setFilmStage]=useState('story');
  const [narrow,setNarrow]=useState(()=>publicReplay&&window.matchMedia('(max-width: 700px)').matches);
  const [showMap,setShowMap]=useState(false);
  useEffect(()=>{
    if(!publicReplay)return;
    const query=window.matchMedia('(max-width: 700px)');
    const update=()=>setNarrow(query.matches);
    query.addEventListener('change',update);
    update();
    return ()=>query.removeEventListener('change',update);
  },[]);
  const live=useLive(!publicReplay && mode==='live');
  const replay=useMemo(()=>replaySnapshot(step),[step]);
  const snapshot=mode==='replay'?replay:(live.snapshot||empty);
  const frame=frames[step];
  const counts=project(snapshot).reduce((a,t)=>({active:a.active+t.counts.active,queued:a.queued+t.counts.queued,
    success:a.success+t.counts.success,attention:a.attention+t.counts.attention}),{active:0,queued:0,success:0,attention:0});
  useEffect(()=>{
    if(!playing || mode!=='replay') return;
    if(filmStage==='opening'){
      const timer=setTimeout(()=>setFilmStage('story'),3200);
      return ()=>clearTimeout(timer);
    }
    const timer=setTimeout(()=>{
      if(step===frames.length-1){
        setPlaying(false);
        if(presentation)setFilmStage('closing');
      }else setStep(s=>s+1);
    },5500);
    return ()=>clearTimeout(timer);
  },[playing,step,mode,filmStage,presentation]);
  const togglePlayback=()=>{
    if(playing){setPlaying(false);return;}
    if(step===frames.length-1||filmStage==='closing'){setStep(0);setFilmStage(presentation?'opening':'story');}
    else if(step===0)setFilmStage(presentation?'opening':'story');
    setPlaying(true);
  };
  useEffect(()=>{
    const key=e=>{
      if(e.key==='Escape'){setPresentation(false);setFilmStage('story');setPlaying(false);}
      if(e.code==='Space' && presentation && mode==='replay' && !e.repeat && !['BUTTON','INPUT','A'].includes(e.target?.tagName)){
        e.preventDefault();togglePlayback();
      }
    };
    window.addEventListener('keydown',key);
    return ()=>window.removeEventListener('keydown',key);
  },[presentation,mode,playing,step,filmStage]);
  const switchMode=next=>{if(publicReplay)return;setPlaying(false);setFilmStage('story');setMode(next);};
  const enterPresentation=()=>{setPresentation(true);if(publicReplay){setStep(0);setFilmStage('opening');setPlaying(true);}};
  const exitPresentation=()=>{setPresentation(false);setFilmStage('story');setPlaying(false);};
  const film=presentation&&mode==='replay';
  const compact=publicReplay&&narrow&&!showMap;
  const selectScene=index=>{setPlaying(false);setFilmStage('story');setStep(index);};
  const transport=mode==='replay'&&<section className="transport" aria-label="Replay controls">
      <button onClick={()=>selectScene(0)}>Restart</button>
      <button className="primary" onClick={togglePlayback}>{playing?'Pause':'Play story'}</button>
      <input type="range" min="0" max={frames.length-1} value={step} aria-label="Replay scene"
        onChange={e=>selectScene(Number(e.target.value))}/>
      <span>{step+1} / {frames.length}</span>
    </section>;
  return <main className={(publicReplay?'public-replay ':'')+(presentation?'presentation'+(film?' film':''):'')}>
    <header className="header"><div className="brand"><BrandMark className="brand-mark"/>
      <div><h1>Agentiplex<span> / Collaboration</span></h1><p>The communication layer for autonomous AI agent teams.</p></div></div>
      {film&&<div className="film-header-tag">ILLUSTRATIVE EXPLAINER</div>}
      <div className="header-actions">
        {!publicReplay&&<div className="switch" aria-label="Data source">
          <button aria-pressed={mode==='replay'} onClick={()=>switchMode('replay')}>Illustrative replay</button>
          <button aria-pressed={mode==='live'} onClick={()=>switchMode('live')}>Live local demo</button>
        </div>}
        {publicReplay&&<a className="repo-link" href="https://github.com/tbrandenburg/agentiplex">GitHub</a>}
        <button onClick={presentation?exitPresentation:enterPresentation}>{presentation?'Exit presentation':'Presentation'}</button>
      </div>
    </header>
    <section className="intro" aria-live="polite">
      <div><div className="eyebrow">{mode==='replay'?'ILLUSTRATIVE SCENARIO · NOT LIVE TELEMETRY':'READ-ONLY · TRUSTED-LOCAL DEMO'}</div>
      <h2>{mode==='replay'?(film||publicReplay?storyTitles[step][0]:frame.title):'Observed collaboration'}</h2>
      <p>{mode==='replay'?(film||publicReplay?storyTitles[step][1]:frame.caption):'Bounded dashboard snapshots, refreshed by SSE and polling. No inferred sender or online status.'}</p></div>
      <div className="status">{mode==='replay'?('Scene '+(step+1)+' / '+frames.length):live.status}
        {mode==='live' && <small>{live.stream}{live.updated?' · '+live.updated.toLocaleTimeString():''}</small>}</div>
    </section>
    {publicReplay&&transport}
    <section className="metrics" aria-label="Visible delivery records">
      {[['Registered agents',snapshot.agents.length,'neutral'],['Active',counts.active,'active'],
        ['Queued',counts.queued,'queued'],['Completed',counts.success,'success'],
        ['Needs attention',counts.attention,'attention']].map(([label,n,tone])=>
        <div key={label} className={'metric '+tone}><small>{label}</small><strong>{n}</strong></div>)}
    </section>
    <section className="workspace">
      <div className="network panel"><div className="panel-title"><h3>Agent network</h3>
          {publicReplay&&narrow?<button className="map-toggle" onClick={()=>setShowMap(v=>!v)}>{compact?'Network map':'Agent cards'}</button>:<span>Delivery projection · not a workflow</span>}</div>
        <div className={'graph'+(compact?' compact':'')}>{compact?<AgentOverview snapshot={snapshot} restarting={frame.restarting}/>:<Graph key={publicReplay?String(narrow):'local'} presentation={presentation} snapshot={snapshot} animate={mode==='live'?live.status==='Snapshot current':playing}
          restarting={mode==='replay'&&frame.restarting}/>}</div>
        {publicReplay&&narrow&&showMap&&<div className="map-help">Pinch or use + / − to zoom. Drag to explore.</div>}
        <div className="legend"><span>Grey: registered · colored: stored delivery state</span>
          {Object.entries(colors).filter(([k])=>k!=='idle').map(([k,c])=><span key={k}><i style={{background:c}}/>{k}</span>)}</div>
      </div>
      <aside className="panel activity"><div className="panel-title"><h3>{film||publicReplay?'The story':'Event timeline'}</h3><span>{publicReplay?'8 interactive scenes':mode==='replay'?'Scripted scenes':'Recent retained events'}</span></div>
        {publicReplay&&!presentation?<ol className="scene-list">{storyTitles.map((scene,i)=><li key={i}>
          <button className={'scene-button '+(step===i?'current-scene':'')} aria-current={step===i?'step':undefined} onClick={()=>selectScene(i)}>
            <span className="scene-number">{String(i+1).padStart(2,'0')}</span><span className="scene-copy"><strong>{scene[2]}</strong><small>{scene[3]}</small></span><span className="scene-indicator" aria-hidden="true">{i<step?'✓':step===i?'▶':'›'}</span>
          </button>
        </li>)}</ol>:<ol>{(film?timeline(snapshot.events).slice(0,4):timeline(snapshot.events)).map(e=><li key={e.sequence} className={film&&e.sequence===step+1?'current-scene':''}>
          <div><span className="sequence">{film?String(e.sequence).padStart(2,'0'):'#'+e.sequence}</span><strong>{film?storyTitles[e.sequence-1][2]:e.kind}</strong></div>
          <small title={e.id}>{film?storyTitles[e.sequence-1][3]:e.id+(e.state?' · '+e.state:'')}</small>
          {e.at&&<time dateTime={e.at}>{new Date(e.at).toLocaleTimeString()}</time>}
        </li>)}</ol>}
        {film&&<div className="film-progress"><span>COLLABORATION JOURNEY</span><div>{frames.map((_,i)=><i key={i} className={i<=step?'reached':''}/>)}</div><small>{step+1} of {frames.length} scenes</small></div>}
        {!snapshot.events.length&&<p className="muted">{mode==='live'?'No retained events available. Start the engineering-team demo.':'No events.'}</p>}
      </aside>
    </section>
    {!publicReplay&&transport}
    <footer><span>Bring your own agents. Build your own organization.</span>
      <a href="https://github.com/tbrandenburg/agentiplex">Open source · GitHub</a></footer>
    {film&&filmStage!=='story'&&<FilmCard ending={filmStage==='closing'}/>}
    {publicReplay&&presentation&&<div className="public-film-controls" aria-label="Presentation controls">
      <button onClick={togglePlayback}>{playing?'Pause film':'Play film'}</button>
      <button onClick={exitPresentation}>Exit film</button>
    </div>}
  </main>;
}
