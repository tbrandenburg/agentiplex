export function stateTone(state) {
  if (state === 'completed') return 'success';
  if (['preparing', 'queued'].includes(state)) return 'queued';
  if (['attempting', 'accepted', 'continuing'].includes(state)) return 'active';
  return 'attention';
}

export function normalizeSnapshot(value) {
  if (!value || !['agents', 'collections', 'deliveries', 'events'].every(key => Array.isArray(value[key]))) {
    throw new Error('Unexpected dashboard response');
  }
  return value;
}

export function recipientsFor(delivery) {
  if (delivery.children?.length) {
    return delivery.children.map(child => ({ id: child.id, target: child.target, state: child.state }));
  }
  return [{ id: delivery.id, target: delivery.assignedAgent || delivery.target, state: delivery.state,
    collection: delivery.kind === 'dispatch' && !delivery.assignedAgent ? 'pool'
      : delivery.kind === 'broadcast' ? 'group' : null }];
}

export function project(snapshot) {
  const agentKeys = new Set(snapshot.agents.map(agent => agent.id));
  const collectionKeys = new Set(snapshot.collections.map(collection => collection.kind + ':' + collection.id));
  const deliveries = new Map();
  for (const delivery of snapshot.deliveries) {
    for (const recipient of recipientsFor(delivery)) {
      if (!recipient.target) continue;
      const isAgent = !recipient.collection && agentKeys.has(recipient.target);
      const collectionKey = recipient.collection + ':' + recipient.target;
      const key = isAgent ? 'agent:' + recipient.target
        : recipient.collection && collectionKeys.has(collectionKey) ? 'collection:' + collectionKey
          : 'target:' + (recipient.collection ? collectionKey : recipient.target);
      const list = deliveries.get(key) || [];
      list.push({ ...recipient, kind: delivery.kind });
      deliveries.set(key, list);
    }
  }
  const targets = [
    ...snapshot.agents.map(agent => ({ key: 'agent:' + agent.id, label: agent.id, type: 'agent', agent })),
    ...snapshot.collections.filter(c => deliveries.has('collection:' + c.kind + ':' + c.id))
      .map(c => ({ key: 'collection:' + c.kind + ':' + c.id, label: c.id, type: c.kind })),
    ...[...deliveries.keys()].filter(key => key.startsWith('target:'))
      .map(key => ({ key, label: key.slice(7), type: 'unresolved target' })),
  ].sort((a,b) => a.key.localeCompare(b.key));
  return targets.map(target => {
    const records = deliveries.get(target.key) || [];
    const counts = { active: 0, queued: 0, success: 0, attention: 0 };
    for (const record of records) counts[stateTone(record.state)]++;
    const tone = ['attention', 'active', 'queued', 'success'].find(t => counts[t]) || 'idle';
    return { ...target, records, counts, tone };
  });
}

export function timeline(events) {
  return [...new Map(events.filter(event => Number.isSafeInteger(event.sequence) && event.sequence > 0)
    .map(event => [event.sequence, event])).values()].sort((a,b) => b.sequence - a.sequence).slice(0,80);
}
