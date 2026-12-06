import test from 'node:test';
import assert from 'node:assert/strict';
import { project, timeline, normalizeSnapshot, stateTone } from './model.mjs';
import { frames,replaySnapshot } from './replay.mjs';

const snapshot=(deliveries)=>({agents:[{id:'tester-1'},{id:'tester-2'}],collections:[{id:'testers',kind:'pool'}],deliveries,events:[]});
test('pool assignment is one actual recipient, never speculative fan-out',()=>{
  let t=project(snapshot([{id:'job',kind:'dispatch',target:'testers',assignedAgent:'tester-1',state:'accepted'}]));
  assert.equal(t.find(a=>a.key==='agent:tester-1').counts.active,1);
  assert.equal(t.find(a=>a.key==='agent:tester-2').records.length,0);
  t=project(snapshot([{id:'job',kind:'dispatch',target:'testers',state:'queued'}]));
  assert.equal(t.find(a=>a.key==='collection:pool:testers').counts.queued,1);
});
test('broadcast children retain their separate observed states',()=>{
  const t=project(snapshot([{id:'broadcast',kind:'broadcast',target:'team',state:'partial',children:[
    {id:'child1',target:'tester-1',state:'completed'},{id:'child2',target:'tester-2',state:'uncertain'}]}]));
  assert.equal(t.find(a=>a.key==='agent:tester-1').tone,'success');
  assert.equal(t.find(a=>a.key==='agent:tester-2').tone,'attention');
  assert.equal(t.reduce((sum,a)=>sum+a.records.length,0),2);
});
test('unregistered recipients are explicitly unresolved; unknown states need attention',()=>{
  const t=project(snapshot([{id:'missing',target:'unknown',state:'future-state'}]));
  assert.equal(t.find(a=>a.key==='target:unknown').type,'unresolved target');
  assert.equal(stateTone('future-state'),'attention');
});
test('timeline is bounded, deduplicated and sorted',()=>{
  const events=Array.from({length:100},(_,i)=>({sequence:i+1}));
  assert.deepEqual(timeline([...events,{sequence:100}]).map(e=>e.sequence),Array.from({length:80},(_,i)=>100-i));
});
test('replay preserves the original quality delivery across restart',()=>{
  const queued=replaySnapshot(5).deliveries.find(d=>d.id==='quality-check');
  const restarted=replaySnapshot(6).deliveries.find(d=>d.id==='quality-check');
  const completed=replaySnapshot(7).deliveries.find(d=>d.id==='quality-check');
  assert.deepEqual(restarted,queued);
  assert.equal(completed.id,queued.id);
  assert.equal(completed.state,'completed');
  for(let i=0;i<frames.length;i++) assert.doesNotThrow(()=>project(normalizeSnapshot(replaySnapshot(i))));
});
test('invalid API shapes fail instead of silently appearing empty',()=>{
  assert.throws(()=>normalizeSnapshot({agents:[]}),/Unexpected dashboard response/);
});
