import type { Connection, ConnectionDevice } from '@bindings/token-monitor-turzx/internal/usage/models';
import type { Draft } from './SettingsDraft';

export type EditTarget = 'pc' | 'server' | 'read' | 'send';
export type Role = 'Hub' | 'Collector' | 'Display';
// Only draw other PCs' subscriptions and co-located roles when explicitly supplied.
// The existing Hub snapshot reports upload paths, not subscriptions.
export type NetworkConnection = Omit<Connection, 'devices'> & {
  devices: (ConnectionDevice & { hostedHubId?: string; displaySource?: 'parent' | 'local' })[] | null;
};

export type GraphNode = {
  id: string;
  title: string;
  status?: string;
  local?: boolean;
  uploadControl?: { enabled: boolean; toggle: () => void };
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
export const cardHeight = (item: GraphNode) => 74 + 30 * Object.keys(item.roles).length + (item.uploadControl ? 40 : 0);

function node(id: string, title: string, edit?: EditTarget): GraphNode {
  return { id, title, edit, roles: {}, children: [], x: 0, y: 0 };
}

export function connectionGraph(draft: Draft, data: NetworkConnection | undefined, example: boolean, uploadControl?: GraphNode['uploadControl']) {
  const { hubEnabled: host, collectorEnabled: collect, upstreamEnabled: send, sameHub } = draft;
  const remote = draft.source === 'Hub';
  const localOnly = !remote && !host;
  const shared = remote && send && sameHub;
  const total = example ? localOnly ? 120 : shared && collect ? 200 : 80 : data?.todayTokens ?? null;
  const devices = data?.devices ?? [];
  const pc = node('pc', draft.nodeName || (host && draft.hubId) || draft.nodeId || 'This PC', host ? 'server' : 'pc');
  pc.local = true;
  pc.uploadControl = uploadControl;
  pc.roles.Display = total;
  if (host) pc.roles.Hub = remote ? null : total;
  if (localOnly || collect) pc.roles.Collector = localOnly ? total : example ? 120 : null;
  const root = remote ? node('root', data?.hubId || 'Display Hub', 'read') : pc;
  if (remote) {
    root.roles.Hub = total;
    root.status = data?.readOK == null ? undefined : data.readOK ? 'online' : 'offline';
  }

  const routes = new Map<GraphNode, Edge>();
  function attach(child: GraphNode, parent: GraphNode, upload: Result) {
    parent.children.push(child);
    routes.set(child, { child, parent, upload, offset: 0 });
  }
  const hubs = new Map<string, GraphNode>();
  const localDisplays: GraphNode[] = [];
  const localSend = collect && data?.collectOK === false ? false : data?.sendOK ?? null;

  for (const device of localOnly ? [] : devices) {
    let parent = root;
    // Via is stored in upload order, starting with the Hub nearest the device.
    for (const hop of [...(device.via ?? [])].reverse()) {
      const path = parent.id + '/' + hop;
      let relay = hubs.get(path);
      if (!relay) {
        const local = shared && host && parent === root && hop === draft.hubId;
        relay = local ? pc : node(path, hop);
        relay.roles.Hub = 0;
        hubs.set(path, relay);
        attach(relay, parent, local ? localSend : null);
      }
      relay.roles.Hub = (relay.roles.Hub ?? 0) + device.todayTokens;
      if (device.status === 'online') relay.status = 'online';
      parent = relay;
    }
    const local = device.nodeId === draft.nodeId && (parent === pc || (shared && !host && parent === root));
    if (local) {
      pc.status = device.status;
      pc.roles.Collector = device.todayTokens;
      continue;
    }
    const hosted = device.hostedHubId && device.hostedHubId === (device.via?.[0] ?? data?.hubId);
    const deviceNode = hosted ? parent : node('device:' + device.nodeId, device.nodeName || device.nodeId);
    deviceNode.roles.Collector = device.todayTokens;
    deviceNode.status = device.status;
    if (!hosted) {
      const upload = !remote && data?.listenOK === false ? false
        : data?.readOK && device.status === 'online' ? true : null;
      attach(deviceNode, parent, upload);
    }
    if (device.displaySource === 'local') {
      localDisplays.push(deviceNode);
    } else if (device.displaySource === 'parent') {
      const edge = routes.get(deviceNode);
      if (edge) edge.stream = device.status === 'online' ? true : null;
    }
  }
  // A Hub's own Display uses its final total, including devices listed after it.
  for (const item of localDisplays) item.roles.Display = item.roles.Hub ?? null;
  if (example && remote) {
    const sample = node('example', 'Example device');
    sample.roles.Collector = 80;
    attach(sample, root, null);
  }
  const edges = [...routes.values()];
  for (const edge of edges) {
    if (edge.child !== pc && edge.child.roles.Hub !== undefined && edge.child.status === 'online' && data?.readOK) {
      edge.upload = true;
    }
    if (edge.stream !== undefined) edge.child.roles.Display = edge.stream ? edge.parent.roles.Hub ?? null : null;
  }

  // Stack subtrees in separate vertical bands. A relay shares the band of its children.
  const nodes: GraphNode[] = [];
  const gap = 18;
  let depth = 0;
  function place(item: GraphNode, level: number, top: number): number {
    depth = Math.max(depth, level);
    item.x = -level * column;
    let height = 0;
    const count = item.children.length;
    const step = count > 1 ? Math.min(36, (cardHeight(item) - 32) / (count - 1)) : 0;
    for (const [index, child] of item.children.entries()) {
      routes.get(child)!.offset = (index - (count - 1) / 2) * step;
      if (height) height += gap;
      height += place(child, level + 1, top + height);
    }
    height = Math.max(cardHeight(item), height);
    item.y = top + (height - cardHeight(item)) / 2;
    nodes.push(item);
    return height;
  }
  let height = place(root, 0, 0);
  let right = 0;
  if (remote) {
    const route = routes.get(pc);
    if (route) {
      route.stream = data?.readOK ?? null;
    } else {
      right++;
      pc.x = column;
      nodes.push(pc);
      edges.push({ child: pc, parent: root, upload: shared ? localSend : undefined, stream: data?.readOK ?? null, offset: 0 });
    }
  }
  if (send && !shared) {
    const upstream = node('send', 'Upstream Hub', 'send');
    upstream.roles.Hub = null;
    upstream.x = ++right * column;
    nodes.push(upstream);
    edges.push({ child: pc, parent: upstream, upload: localSend, offset: 0 });
  }
  const treeHeight = height;
  for (const item of nodes) height = Math.max(height, cardHeight(item));
  for (const item of nodes) {
    item.y = item.x > 0 ? (height - cardHeight(item)) / 2 : item.y + (height - treeHeight) / 2;
    item.x += depth * column;
  }
  return { nodes, edges, width: (depth + right) * column + cardWidth, height };
}
