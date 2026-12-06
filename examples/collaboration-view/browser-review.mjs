// Real Chromium rendering, using the same dependency-free CDP approach as
// engineering-team/browser-check.mjs. Never synthesizes screenshot pixels.
import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { mkdir, mkdtemp, readFile, writeFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { beginRecording } from './recording.mjs';

const [out, phase, deliveryId] = process.argv.slice(2);
assert(out && ['replay','queued','restarted','recovered','record-replay','record-live','public'].includes(phase), 'Expected output directory and review phase');
const profile=await mkdtemp(join(tmpdir(),'agentiplex-review-'));
await mkdir(out,{recursive:true});
const flags=['--headless','--disable-dev-shm-usage','--remote-debugging-port=0','--user-data-dir='+profile,'about:blank'];
if(process.env.CI==='true') flags.unshift('--no-sandbox');
const chrome=spawn(process.env.CHROME_BIN || 'google-chrome',flags,{stdio:'ignore'});
let spawnError,ws,recording;
chrome.on('error',e=>{spawnError=e;});
const exited=new Promise(resolve=>chrome.once('close',resolve));
const notes=[];
async function eventually(fn,timeout=20000){
  const end=Date.now()+timeout;
  let last;
  while(Date.now()<end){
    if(spawnError)throw spawnError;
    try{const value=await fn();if(value)return value;}catch(e){last=e;}
    await delay(150);
  }
  throw new Error('Review assertion timed out: '+(last?.message||phase));
}
try {
  const port=await eventually(async()=> (await readFile(join(profile,'DevToolsActivePort'),'utf8')).split('\n')[0]);
  const pages=await (await fetch('http://127.0.0.1:'+port+'/json/list')).json();
  ws=new WebSocket(pages.find(p=>p.type==='page').webSocketDebuggerUrl);
  await new Promise((resolve,reject)=>{
    const timer=setTimeout(()=>reject(new Error('CDP connection timeout')),5000);
    ws.addEventListener('open',()=>{clearTimeout(timer);resolve();},{once:true});
    ws.addEventListener('error',()=>{clearTimeout(timer);reject(new Error('CDP connection failed'));},{once:true});
  });
  let next=0;
  const calls=new Map();
  ws.addEventListener('message',e=>{
    const m=JSON.parse(e.data), cb=calls.get(m.id);
    if(cb){calls.delete(m.id);cb(m);}
  });
  function cdp(method,params={}){
    const id=++next;
    return new Promise((resolve,reject)=>{
      const timer=setTimeout(()=>{calls.delete(id);reject(new Error(method+' timed out'));},10000);
      calls.set(id,m=>{clearTimeout(timer);if(m.error)reject(new Error(m.error.message));else resolve(m.result);});
      ws.send(JSON.stringify({id,method,params}));
    });
  }
  async function evaluate(expression){
    const result=await cdp('Runtime.evaluate',{expression,returnByValue:true,awaitPromise:true});
    if(result.exceptionDetails)throw new Error(result.exceptionDetails.exception?.description||result.exceptionDetails.text);
    return result.result.value;
  }
  const visibleAgents='document.querySelectorAll(".agent-card").length===6 && document.querySelectorAll(".hub").length===1';
  const click=label=>evaluate('[...document.querySelectorAll("button")].find(b=>b.textContent.trim()==='+JSON.stringify(label)+')?.click()');
  const metrics='Object.fromEntries([...document.querySelectorAll(".metric")].map(e=>[e.querySelector("small").textContent,Number(e.querySelector("strong").textContent)]))';
  await cdp('Emulation.setDeviceMetricsOverride',{width:1920,height:1080,deviceScaleFactor:1,mobile:false});
  const requests=[];
  if(phase==='public'){
    ws.addEventListener('message',e=>{
      const m=JSON.parse(e.data);
      if(m.method==='Network.requestWillBeSent')requests.push(m.params.request.url);
    });
    await cdp('Network.enable');
  }
  await cdp('Page.navigate',{url:phase==='public'?'http://127.0.0.1:4173/agentiplex/':'http://127.0.0.1:5173/'});
  await eventually(()=>evaluate(visibleAgents));
  async function capture(name){
    await evaluate('document.fonts.ready.then(()=>true)');
    try {
      await eventually(()=>evaluate('(()=>{const g=document.querySelector(".graph").getBoundingClientRect();const nodes=[...document.querySelectorAll(".agent-card,.hub")].map(e=>e.getBoundingClientRect());return nodes.length===7 && nodes.every(n=>n.width>100 && n.left>=g.left+8 && n.right<=g.right-8 && n.top>=g.top+8 && n.bottom<=g.bottom-8)})()'));
    } catch(error) {
      const geometry=await evaluate('(()=>{const rect=e=>e.getBoundingClientRect().toJSON();return {graph:rect(document.querySelector(".graph")),nodes:[...document.querySelectorAll(".agent-card,.hub")].map(e=>({label:e.querySelector("strong").textContent,...rect(e)})),transform:document.querySelector(".react-flow__viewport")?.style.transform}})()');
      await writeFile(join(out,name+'-fit-failure.json'),JSON.stringify(geometry,null,2));
      throw error;
    }
    await delay(300);
    const image=await cdp('Page.captureScreenshot',{format:'png',fromSurface:true,captureBeyondViewport:false});
    const bytes=Buffer.from(image.data,'base64');
    assert.equal(bytes.readUInt32BE(16),1920);assert.equal(bytes.readUInt32BE(20),1080);
    await writeFile(join(out,name+'.png'),bytes);
    const layout=await evaluate('(()=>{const box=e=>{const r=e.getBoundingClientRect();return {x:r.x,y:r.y,width:r.width,height:r.height,bottom:r.bottom}};return {viewport:[innerWidth,innerHeight],pageHeight:document.documentElement.scrollHeight,heading:document.querySelector("h2").textContent,metrics:'+metrics+',graph:box(document.querySelector(".graph")),nodes:[...document.querySelectorAll(".agent-card,.hub")].map(e=>({label:e.querySelector("strong").textContent,...box(e)})),edges:document.querySelectorAll(".react-flow__edge").length,legend:box(document.querySelector(".legend")),timeline:box(document.querySelector(".activity")),status:document.querySelector(".status").innerText}})()');
    notes.push({file:name+'.png',...layout});
    assert(layout.pageHeight<=1080,'Page exceeds recording viewport');
    assert(layout.legend.bottom<=1080 && layout.timeline.bottom<=1080,'Panel clipped');
    console.log('Captured '+name+'.png',JSON.stringify(layout.metrics));
  }
  if(phase==='public'){
    assert(await evaluate('!!document.querySelector("main.public-replay") && !document.querySelector(".switch")'),'Production must be replay-only');
    await capture('public-desktop');
    assert(await evaluate('Array.from(document.querySelectorAll(".react-flow__controls button svg")).length>=3 && Array.from(document.querySelectorAll(".react-flow__controls button svg")).every(e=>e.getBoundingClientRect().width>=10 && e.getBoundingClientRect().height>=10)'),'Graph controls have missing or collapsed icons');
    const desktopAlignment=await evaluate('(()=>{const box=e=>e.getBoundingClientRect();const cards=[...document.querySelectorAll(".agent-card")].map(box).sort((a,b)=>a.y-b.y);const hub=box(document.querySelector(".hub"));const mid=(cards[2].top+cards[2].bottom)/2;return {hubCenterDelta:Math.abs((hub.top+hub.bottom)/2-mid),sceneCount:document.querySelectorAll(".scene-button").length,metricHeights:[...document.querySelectorAll(".metric")].map(e=>box(e).height),panelDelta:Math.abs(box(document.querySelector(".network")).bottom-box(document.querySelector(".activity")).bottom)}})()');
    assert(desktopAlignment.hubCenterDelta<2,'Hub is not vertically centered');
    assert.equal(desktopAlignment.sceneCount,8);
    assert(Math.max(...desktopAlignment.metricHeights)-Math.min(...desktopAlignment.metricHeights)<2,'Metric heights differ');
    assert(desktopAlignment.panelDelta<2,'Workspace panel bottoms do not align');
    await evaluate('document.querySelectorAll(".scene-button")[6].click()');
    await eventually(()=>evaluate('document.querySelector(".status").textContent==="Scene 7 / 8"'));
    await capture('public-desktop-restart');
    await click('Restart');
    await cdp('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:true});
    await cdp('Emulation.setTouchEmulationEnabled',{enabled:true,maxTouchPoints:1});
    await eventually(()=>evaluate('document.querySelectorAll(".overview-agent").length===6'));
    const horizontal='document.documentElement.scrollWidth<=innerWidth+1';
    assert(await evaluate(horizontal),'Mobile horizontal overflow');
    assert(await evaluate('document.querySelector(".transport").getBoundingClientRect().top<document.querySelector(".graph").getBoundingClientRect().top'),'Replay controls must precede graph');
    async function mobileCapture(name){
      await evaluate('document.fonts.ready.then(()=>true)');
      const image=await cdp('Page.captureScreenshot',{format:'png',fromSurface:true,captureBeyondViewport:false});
      await writeFile(join(out,name+'.png'),Buffer.from(image.data,'base64'));
    }
    await mobileCapture('public-phone');
    const mobileAlignment=await evaluate('(()=>{const r=e=>e.getBoundingClientRect();const m=[...document.querySelectorAll(".metric")].map(r);const container=r(document.querySelector(".metrics"));return {lastRowFullWidth:Math.abs(m[4].right-container.right)<2&&Math.abs(m[3].left-container.left)<2,firstRowAligned:Math.abs(m[0].top-m[1].top)<2&&Math.abs(m[1].top-m[2].top)<2,secondRowAligned:Math.abs(m[3].top-m[4].top)<2,agentCount:document.querySelectorAll(".overview-agent").length}})()');
    assert(mobileAlignment.lastRowFullWidth&&mobileAlignment.firstRowAligned&&mobileAlignment.secondRowAligned,'Mobile metric grid is not aligned');
    await evaluate('document.querySelector(".network").scrollIntoView({block:"start"})');
    await mobileCapture('public-phone-network');
    await click('Network map');
    await eventually(()=>evaluate(visibleAgents));
    await click('Agent cards');
    await eventually(()=>evaluate('document.querySelectorAll(".overview-agent").length===6'));
    await evaluate('window.scrollTo(0,0)');
    await click('Play story');
    await eventually(()=>evaluate('document.querySelector(".status").textContent==="Scene 2 / 8"'),10000);
    await click('Pause');
    await click('Presentation');
    await eventually(()=>evaluate('!!document.querySelector(".film-card.opening")'));
    await delay(800);
    assert(await evaluate(horizontal),'Mobile title overflow');
    await mobileCapture('public-phone-film');
    await click('Pause film');
    await click('Exit film');
    await eventually(()=>evaluate('!document.querySelector("main").classList.contains("presentation")'));
    await click('Restart');
    await eventually(()=>evaluate('document.querySelector(".status").textContent==="Scene 1 / 8"'));
    assert(requests.every(url=>url.startsWith('http://127.0.0.1:4173/agentiplex/')||url.startsWith('data:')),'Public replay requested an external or non-site resource: '+JSON.stringify(requests));
    assert(!requests.some(url=>url.includes('/api/v1/')),'Public replay attempted a daemon API request');
    await writeFile(join(out,'public-network.json'),JSON.stringify(requests,null,2));
    await writeFile(join(out,'public-alignment.json'),JSON.stringify({desktop:desktopAlignment,mobile:mobileAlignment},null,2));
    console.log('PASS: nested static build, mobile layout and playback, presentation exit, zero API requests');
  } else if(phase==='record-replay'){
    await click('Presentation');
    await capture('record-replay-start');
    recording=await beginRecording(cdp,out,'marketing-replay');
    await click('Play story');
    await eventually(()=>evaluate('!!document.querySelector(".film-card.opening")'));
    recording.mark('opening title');
    await eventually(()=>evaluate('!document.querySelector(".film-card")'),8000);
    recording.mark('scene 1: discovery',{heading:await evaluate('document.querySelector(".intro h2").textContent'),metrics:await evaluate(metrics)});
    for(let i=2;i<=8;i++){
      await eventually(()=>evaluate('document.querySelector(".status").textContent==="Scene '+i+' / 8"'),12000);
      assert(await evaluate('document.querySelector(".header-actions").getBoundingClientRect().width===0 && !document.querySelector(".react-flow__controls")'),'Presentation controls visible');
      if([3,4,5].includes(i)){
        await eventually(()=>evaluate('document.querySelectorAll(".message-particle").length>0'));
        // Confirm an actual particle travels, not merely that the SVG exists.
        const position='(()=>{const p=document.querySelector(".message-particle circle:nth-child(2)").getBoundingClientRect();return [p.x,p.y]})()';
        const first=await evaluate(position);
        await delay(350);
        const second=await evaluate(position);
        assert(Math.hypot(first[0]-second[0],first[1]-second[1])>3,'Active particle is not moving');
      }else assert(await evaluate('document.querySelectorAll(".message-particle").length===0'),'Particles without active delivery');
      recording.mark('scene '+i,{heading:await evaluate('document.querySelector(".intro h2").textContent'),metrics:await evaluate(metrics)});
    }
    await eventually(()=>evaluate('!!document.querySelector(".film-card.closing")'),12000);
    recording.mark('closing title');
    await delay(4000);
    const complete=recording;recording=null;
    await complete.finish();
  } else if(phase==='record-live'){
    const control=deliveryId;
    assert(control,'Expected private control directory');
    await click('Live local demo');
    await eventually(()=>evaluate(visibleAgents+' && document.querySelector(".status").innerText.includes("SSE connected") && document.querySelector(".status").innerText.includes("Snapshot current")'));
    await click('Presentation');
    await capture('record-live-start');
    recording=await beginRecording(cdp,out,'live-collaboration');
    recording.mark('discovery',{metrics:await evaluate(metrics)});
    await writeFile(join(control,'ack'),'ready');
    const status='document.querySelector(".status").innerText';
    for(const checkpoint of ['queued','stale','restarted','recovered']){
      await eventually(async()=> (await readFile(join(control,'phase'),'utf8')).trim()===checkpoint,120000);
      const current='('+status+').includes("Snapshot current") && ('+status+').includes("SSE connected")';
      const condition=checkpoint==='stale'?'('+status+').includes("Snapshot stale")':
        current+' && ('+metrics+')["Queued"]==='+ (checkpoint==='recovered'?0:1) +' && ('+metrics+')["Completed"]==='+ (checkpoint==='recovered'?12:11);
      await eventually(()=>evaluate(condition),25000);
      recording.mark(checkpoint,{status:await evaluate(status),metrics:await evaluate(metrics)});
      await delay(checkpoint==='recovered'?3500:1500);
      await writeFile(join(control,'ack'),checkpoint);
    }
    const complete=recording;recording=null;
    await complete.finish();
  } else if(phase==='replay'){
    const names=['discovery','queued','accepted','handoff','pool','offline','restart','recovered'];
    for(let i=0;i<names.length;i++){
      await evaluate('(()=>{const e=document.querySelector("input[type=range]");Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,"value").set.call(e,'+i+');e.dispatchEvent(new Event("input",{bubbles:true}));return true})()');
      await eventually(()=>evaluate('document.querySelector(".status").textContent==="Scene '+(i+1)+' / 8"'));
      await capture('replay-'+String(i+1).padStart(2,'0')+'-'+names[i]);
    }
    await click('Restart');
    await click('Play story');
    await eventually(()=>evaluate('document.querySelector(".status").textContent==="Scene 2 / 8"'),10000);
    await click('Presentation');
    await eventually(()=>evaluate('document.querySelector("main").classList.contains("presentation")'));
    await capture('replay-presentation');
  } else {
    assert(deliveryId,'Live review requires original quality delivery ID');
    const endpoint='http://127.0.0.1:18080/api/v1/dashboard';
    const expected=phase==='recovered'?'completed':'queued';
    // An unavailable endpoint may briefly be in an attempting state during
    // normal retry backoff. Wait for the real queued observation.
    const snapshot=await eventually(async()=>{
      const response=await fetch(endpoint);
      assert(response.ok,'Live dashboard endpoint');
      const value=await response.json();
      return value.deliveries.find(d=>d.id===deliveryId)?.state===expected && value;
    });
    assert.equal(snapshot.agents.length,6);
    assert.equal(snapshot.deliveries.length,7);
    assert.equal(snapshot.deliveries.find(d=>d.kind==='broadcast').children.length,6);
    await writeFile(join(out,'live-'+phase+'-snapshot.json'),JSON.stringify(snapshot,null,2));
    await click('Live local demo');
    await eventually(()=>evaluate(visibleAgents+' && document.querySelector(".status").innerText.includes("Snapshot current") && document.querySelector(".status").innerText.includes("SSE connected") && ('+metrics+')["Registered agents"]===6 && ('+metrics+')["Completed"]==='+ (expected==='completed'?12:11) +' && ('+metrics+')["Queued"]==='+ (expected==='completed'?0:1)));
    await capture('live-'+phase);
    if(phase==='recovered'){
      await click('Presentation');
      await capture('live-presentation');
    }
  }
  await writeFile(join(out,phase+'-layout.json'),JSON.stringify(notes,null,2));
} catch(error) {
  // Save an actual diagnostic screen even when the expected view never appears.
  if(ws?.readyState===WebSocket.OPEN){
    try{
      const data=await new Promise((resolve,reject)=>{
        const id=999999, timer=setTimeout(()=>reject(new Error('diagnostic screenshot timeout')),3000);
        ws.addEventListener('message',function listener(e){
          const m=JSON.parse(e.data);if(m.id!==id)return;
          clearTimeout(timer);ws.removeEventListener('message',listener);resolve(m.result?.data);
        });
        ws.send(JSON.stringify({id,method:'Page.captureScreenshot',params:{format:'png',fromSurface:true}}));
      });
      if(data)await writeFile(join(out,'failed-'+phase+'.png'),Buffer.from(data,'base64'));
    }catch{}
  }
  throw error;
} finally {
  if(recording)await recording.finish({encode:false}).catch(()=>{});
  ws?.close();
  if(chrome.pid)chrome.kill();
  await Promise.race([exited,delay(3000)]);
  if(chrome.exitCode===null&&chrome.signalCode===null&&chrome.pid)chrome.kill('SIGKILL');
  await rm(profile,{recursive:true,force:true,maxRetries:3,retryDelay:200});
}
