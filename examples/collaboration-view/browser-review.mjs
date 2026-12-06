// Real Chromium rendering, using the same dependency-free CDP approach as
// engineering-team/browser-check.mjs. Never synthesizes screenshot pixels.
import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { mkdir, mkdtemp, readFile, writeFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';

const [out, phase, deliveryId] = process.argv.slice(2);
assert(out && ['replay','queued','restarted','recovered'].includes(phase), 'Expected output directory and review phase');
const profile=await mkdtemp(join(tmpdir(),'agentiplex-review-'));
await mkdir(out,{recursive:true});
const flags=['--headless','--disable-dev-shm-usage','--remote-debugging-port=0','--user-data-dir='+profile,'about:blank'];
if(process.env.CI==='true') flags.unshift('--no-sandbox');
const chrome=spawn(process.env.CHROME_BIN || 'google-chrome',flags,{stdio:'ignore'});
let spawnError,ws;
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
  await cdp('Page.navigate',{url:'http://127.0.0.1:5173/'});
  await eventually(()=>evaluate(visibleAgents));
  async function capture(name){
    await evaluate('document.fonts.ready.then(()=>true)');
    await eventually(()=>evaluate('(()=>{const g=document.querySelector(".graph").getBoundingClientRect();const nodes=[...document.querySelectorAll(".agent-card,.hub")].map(e=>e.getBoundingClientRect());return nodes.length===7 && nodes.every(n=>n.width>100 && n.left>=g.left-2 && n.right<=g.right+2 && n.top>=g.top-2 && n.bottom<=g.bottom+2)})()'));
    await delay(300);
    const image=await cdp('Page.captureScreenshot',{format:'png',fromSurface:true,captureBeyondViewport:false});
    const bytes=Buffer.from(image.data,'base64');
    assert.equal(bytes.readUInt32BE(16),1920);assert.equal(bytes.readUInt32BE(20),1080);
    await writeFile(join(out,name+'.png'),bytes);
    const layout=await evaluate('(()=>{const box=e=>{const r=e.getBoundingClientRect();return {x:r.x,y:r.y,width:r.width,height:r.height,bottom:r.bottom}};return {viewport:[innerWidth,innerHeight],pageHeight:document.documentElement.scrollHeight,heading:document.querySelector("h2").textContent,metrics:'+metrics+',graph:box(document.querySelector(".graph")),nodes:[...document.querySelectorAll(".agent-card,.hub")].map(e=>({label:e.querySelector("strong").textContent,...box(e)})),edges:document.querySelectorAll(".react-flow__edge").length,legend:box(document.querySelector(".legend")),timeline:box(document.querySelector(".activity")),status:document.querySelector(".status").innerText}})()');
    notes.push({file:name+'.png',...layout});
    console.log('Captured '+name+'.png',JSON.stringify(layout.metrics));
  }
  if(phase==='replay'){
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
  ws?.close();
  if(chrome.pid)chrome.kill();
  await Promise.race([exited,delay(3000)]);
  if(chrome.exitCode===null&&chrome.signalCode===null&&chrome.pid)chrome.kill('SIGKILL');
  await rm(profile,{recursive:true,force:true,maxRetries:3,retryDelay:200});
}
