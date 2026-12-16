import type { Connection, ConnectionDevice } from '@bindings/token-monitor-turzx/internal/usage/models';
import type { Draft } from './SettingsDraft';

export type EditTarget = 'pc' | 'read';
export type Role = 'Hub' | 'Collector' | 'Display';

export type GraphNode = {
  id: string;
  title: string;
  status?: string;
  local?: boolean;
  edit?: EditTarget;
  roles: Partial<Record<Role, number | null>>;
  children: GraphNode[];
  x: number;
  y: number;
};

// Undefined means no such route, null means no result yet.
type Result = boolean | null;
export type Edge = {
  child: GraphNode;
  parent: GraphNode;
  upload?: Result;
  stream?: Result;
  offset: number;
};

export const cardWidth = 206;
const column = cardWidth + 86;
export const cardHeight = (item: GraphNode) => 74 + 30 * Object.keys(item.roles).length;

function node(id: string, title: string, edit?: EditTarget): GraphNode {
  return { id, title, edit, roles: {}, children: [], x: 0, y: 0 };
}

export function connectionGraph(draft: Draft, data?: Connection) {
  const { hubEnabled: host, collectorEnabled: collect, upstreamEnabled: send, displayEnabled: display } = draft;
  const stream = display && draft.source === 'Hub';
  const remote = stream && data?.source === 'Hub' && !draft.destinationChanged ? data : undefined;
  const local = data?.source === 'Local' ? data : undefined;
  const localDevices = data?.localDevices ?? local?.devices ?? [];
  const localTotal = data?.localTodayTokens ?? local?.todayTokens ?? null;
  const own = localDevices.find(device => device.nodeId === draft.nodeId);
  const ownTotal = own?.todayTokens ?? (draft.saved.roles?.hubEnabled ? null : localTotal);
  const hubTotal = draft.saved.roles?.hubEnabled ? localTotal : collect ? ownTotal : null;
  const details = remote?.hubs?.[remote.hubId];
  const hostname = URL.canParse(draft.upstreamUrl) && new URL(draft.upstreamUrl).hostname;
  const upstreamName = remote?.hubName || details?.nodeName || hostname || 'Upstream Hub';
  const upstream = send || stream ? node('root', details?.nodeName || upstreamName, 'read') : undefined;
  if (upstream) {
    upstream.roles.Hub = remote?.todayTokens ?? null;
    if (details?.collectorEnabled) upstream.roles.Collector = null;
    const ok = remote?.readOK ?? data?.sendOK;
    upstream.status = ok == null || draft.destinationChanged ? undefined : ok ? 'online' : 'offline';
  }
  const pc = node('pc', draft.nodeName.trim() || 'This PC', 'pc');
  pc.local = true;
  if (host) pc.roles.Hub = hubTotal;
  if (collect) pc.roles.Collector = ownTotal;
  if (display) pc.roles.Display = stream ? remote?.todayTokens ?? null : host ? hubTotal : ownTotal;

  const routes = new Map<GraphNode, Edge>();
  function attach(child: GraphNode, parent: GraphNode, upload: Result) {
    parent.children.push(child);
    routes.set(child, { child, parent, upload, offset: 0 });
  }
  const hubs = new Map<string, GraphNode>();
  const seen = new Set<string>();
  const displays = new Map<GraphNode, string>();
  if (upstream && details?.displaySource) displays.set(upstream, details.displaySource);

  // A node reported by both Hubs has one card. Prefer the local reading, which
  // may include usage that the next upload has not delivered yet.
  function add(device: ConnectionDevice, root: GraphNode, via: string[]) {
    if (seen.has(device.nodeId)) return;
    seen.add(device.nodeId);
    if (device.nodeId === draft.nodeId) {
      if (collect) {
        pc.roles.Collector = device.todayTokens;
        pc.status = device.status;
      }
      return;
    }
    let parent = root;
    // The wire format lists the nearest Hub first.
    for (const hop of [...via].reverse()) {
      const path = parent.id + '/' + hop;
      let relay = hubs.get(path);
      if (!relay) {
        const info = data?.hubs?.[hop];
        relay = node(path, info?.nodeName || info?.hubName || hop);
        relay.roles.Hub = 0;
        if (info?.collectorEnabled) relay.roles.Collector = null;
        if (info?.displaySource) displays.set(relay, info.displaySource);
        hubs.set(path, relay);
        attach(relay, parent, null);
      }
      relay.roles.Hub = (relay.roles.Hub ?? 0) + device.todayTokens;
      if (!relay.status || device.status === 'online' || (relay.status === 'offline' && device.status === 'stale')) {
        relay.status = device.status;
      }
      parent = relay;
    }
    const hosted = device.hostedHubId && device.hostedHubId === (via[0] ?? (root === pc ? draft.hubId : remote?.hubId));
    const item = hosted ? parent : node('device:' + device.nodeId, device.nodeName || device.nodeId);
    if (hosted && device.nodeName) item.title = device.nodeName;
    item.roles.Collector = device.todayTokens;
    if (item !== upstream) item.status = device.status;
    if (!hosted) attach(item, parent, device.status === 'online' ? true : null);
    if (device.displaySource) displays.set(item, device.displaySource);
  }

  for (const device of localDevices) {
    if (host || device.nodeId === draft.nodeId) add(device, pc, device.via ?? []);
  }
  if (upstream) {
    for (const device of remote?.devices ?? []) {
      const via = device.via ?? [];
      const localRoute = host && via.at(-1) === draft.hubId;
      add(device, localRoute ? pc : upstream, localRoute ? via.slice(0, -1) : via);
    }
  }
  // A Hub's Display uses its final total, including later devices in the snapshot.
  for (const [item, source] of displays) {
    const route = routes.get(item);
    if (source === 'local') item.roles.Display = item.roles.Hub ?? item.roles.Collector ?? null;
    if (source === 'parent') {
      if (route) route.stream = item.status === 'online' ? true : null;
      item.roles.Display = route?.stream ? route.parent.roles.Hub ?? null : null;
    }
  }
  for (const hub of hubs.values()) {
    if (hub.status === 'online') routes.get(hub)!.upload = true;
  }
  const edges = [...routes.values()];
  if (upstream) {
    edges.push({
      child: pc, parent: upstream, offset: 0,
      upload: send ? draft.destinationChanged ? null : data?.sendOK ?? null : undefined,
      stream: stream ? remote?.readOK ?? null : undefined,
    });
  }

  // Assign adjacent, non-overlapping vertical bands to sibling subtrees.
  const nodes: GraphNode[] = [];
  let left = 0;
  let right = 0;
  function place(item: GraphNode, level: number, direction: number, top: number): number {
    left = Math.min(left, level);
    right = Math.max(right, level);
    item.x = level * column;
    let height = 0;
    const count = item.children.length;
    const step = count > 1 ? Math.min(36, (cardHeight(item) - 32) / (count - 1)) : 0;
    for (const [index, child] of item.children.entries()) {
      routes.get(child)!.offset = (index - (count - 1) / 2) * step;
      if (height) height += 18;
      height += place(child, level + direction, direction, top + height);
    }
    height = Math.max(cardHeight(item), height);
    item.y = top + (height - cardHeight(item)) / 2;
    nodes.push(item);
    return height;
  }
  // The two Hubs' branches grow away from their shared link.
  const pcOnRight = upstream && (stream || upstream.children.length > 0);
  const first = pcOnRight && upstream ? upstream : pc;
  const second = pcOnRight ? pc : upstream;
  const firstHeight = place(first, 0, -1, 0);
  const secondHeight = second ? place(second, 1, 1, 0) : 0;
  const height = Math.max(firstHeight, secondHeight);
  for (const item of nodes) {
    item.y += (height - (item.x > 0 ? secondHeight : firstHeight)) / 2;
    item.x -= left * column;
  }
  return { nodes, edges, upstreamName, width: (right - left) * column + cardWidth, height };
}
