// Explicitly illustrative, not captured telemetry. The fictional story mirrors
// the provider-free engineering demo. All actors are A2A simulators in that demo.
const roster = [
  ['pm', 'Planning'], ['architect', 'Architecture'], ['developer', 'Development'],
  ['quality', 'Quality'], ['tester-1', 'Testing'], ['tester-2', 'Testing'],
];
const frame = (title, caption, deliveries, event, unavailable = false, restarting = false) => ({
  title, caption, restarting, deliveries, event, unavailable,
});
const send = (id, target, state) => ({ id, kind: 'send', target, state });
export const frames = [
  frame('Independent agents, one communication layer',
    'Six independent endpoints are registered. Agentiplex discovers and delivers; actors decide what to do.',
    [], ['registry', 'engineering', 'registered']),
  frame('Discover and delegate', 'The operator submits an architecture review. The message is durably queued.',
    [send('review','architect','queued')], ['delivery.state','review','queued']),
  frame('Architecture review in progress', 'The selected endpoint accepts the request.',
    [send('review','architect','accepted')], ['delivery.state','review','accepted']),
  frame('Hand off the result', 'The driver hands the returned architecture text to the developer. This is not a workflow engine.',
    [send('review','architect','completed'),send('implementation','developer','accepted')],
    ['delivery.state','implementation','accepted']),
  frame('Dispatch to a pool', 'One testing delivery is assigned to one eligible member, not the entire pool.',
    [send('review','architect','completed'),send('implementation','developer','completed'),
      {id:'verify',kind:'dispatch',target:'testers',assignedAgent:'tester-1',state:'accepted'}],
    ['delivery.state','verify','accepted']),
  frame('An endpoint becomes unavailable', 'A new quality delivery remains queued rather than being silently lost.',
    [send('review','architect','completed'),send('implementation','developer','completed'),
      {id:'verify',kind:'dispatch',target:'testers',assignedAgent:'tester-1',state:'completed'},
      send('quality-check','quality','queued')],
    ['delivery.state','quality-check','queued'],true),
  frame('Restart without losing the queued delivery', 'Illustrative restart: the original delivery ID remains in durable storage.',
    [send('review','architect','completed'),send('implementation','developer','completed'),
      {id:'verify',kind:'dispatch',target:'testers',assignedAgent:'tester-1',state:'completed'},
      send('quality-check','quality','queued')], ['demo.restart','agentiplex','restarting'],true,true),
  frame('Resume the original delivery', 'After the endpoint returns, the same quality-check delivery completes.',
    [send('review','architect','completed'),send('implementation','developer','completed'),
      {id:'verify',kind:'dispatch',target:'testers',assignedAgent:'tester-1',state:'completed'},
      send('quality-check','quality','completed')],
    ['delivery.state','quality-check','completed']),
];
export function replaySnapshot(index) {
  const current=frames[index];
  return {
    agents: roster.map(([id, skills]) => ({id, skills, kind:'Simulated fixture',
      protocol:'A2A', reachability: id==='quality' && current.unavailable ? 'unreachable' : 'illustrative'})),
    collections:[{id:'engineering',kind:'group',members:roster.map(r=>r[0]).join(', ')},
      {id:'testers',kind:'pool',members:'tester-1, tester-2'}],
    deliveries: current.deliveries,
    events: frames.slice(0,index+1).map((f,i)=>({sequence:i+1,kind:f.event[0],id:f.event[1],state:f.event[2]})),
  };
}

// Presentation copy only: the underlying eight replay snapshots are unchanged.
export const storyTitles=[
  ['Independent agents. One communication layer.','Six A2A endpoints register their capabilities. The agents, not the middleware, decide what to do.','Discover the team','Six independent endpoints'],
  ['Delegate work without a workflow engine.','The architecture review is stored in the durable queue before delivery.','Queue a review','Persisted before delivery'],
  ['Deliver to the right capability.','The selected architecture endpoint accepts the request.','Review accepted','Architecture endpoint'],
  ['Hand off results, not just prompts.','The demo driver passes the returned architecture text to the developer.','Hand off the result','Review → development'],
  ['Choose one available worker.','The testing pool assigns a delivery to one member, rather than broadcasting to every tester.','Assign to a pool','One task · one tester'],
  ['An agent disconnects. Work stays queued.','The quality check remains in durable storage while the endpoint is unreachable.','Endpoint unavailable','Quality check retained'],
  ['Restart the middleware. Keep the work.','The original queued delivery ID survives a restart. No replacement request is created.','Durable restart','Same delivery ID'],
  ['Reconnect. Resume. Complete.','The original quality check completes when the endpoint returns.','Recovery completed','Original delivery completed'],
];
