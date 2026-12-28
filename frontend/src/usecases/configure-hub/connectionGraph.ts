import type { Connection, ConnectionDevice } from '@bindings/token-monitor-turzx/internal/usage/models';
import type { RemoteConfigStatus, RemoteConfigView, RemoteDevice } from '@bindings/token-monitor-turzx/internal/fleet/models';
import type { Draft } from './SettingsDraft';

export type EditTarget = 'pc' | 'remote';
export type Role = 'Hub' | 'Collector' | 'Display';

export type GraphNode = {
  id: string;
  title: string;
  version?: string;
  status?: string;
  local?: boolean;
  edit?: EditTarget;
  targetId?: string;
  remote?: RemoteDevice;
  roles: Partial<Record<Role, number | null>>;
  children?: GraphNode[];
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
export const cardHeight = ({ roles }: GraphNode) =>
  108 + 30 * (Number(roles.Hub !== undefined) + Number(roles.Collector !== undefined) + Number(roles.Display !== undefined));

function node(id: string, title: string, edit?: EditTarget, targetId?: string): GraphNode {
  return { id, title, edit, targetId, roles: {}, version: undefined, status: undefined, remote: undefined, x: 0, y: 0 };
}

export type TokenPeriod = 'todayTokens' | 'monthTokens' | 'allTimeTokens';

export function connectionGraph(
  draft: Draft,
  period: TokenPeriod,
  data?: Connection,
  fleetStatus?: RemoteConfigStatus,
  configuration?: (id: string) => RemoteConfigView | undefined,
) {
  if (fleetStatus?.root && fleetStatus.devices?.some(d => d.id === fleetStatus.root) &&
      fleetStatus.devices.some(d => d.id === fleetStatus.localId && d.route)) {
    return sharedGraph(fleetStatus, period, data);
  }
  const { hubEnabled: host, collectorEnabled: collect, upstreamEnabled: send, displayEnabled: display } = draft.local;
  const stream = display && draft.saved.source === 'Hub';
  const remote = stream && data?.source === 'Hub' ? data : undefined;
  const local = data?.source === 'Local' ? data : undefined;
  const localDevices = data?.localDevices ?? local?.devices ?? [];
  const localKey = { todayTokens: 'localTodayTokens', monthTokens: 'localMonthTokens', allTimeTokens: 'localAllTimeTokens' } as const;
  const localTotal = data?.[localKey[period]] ?? local?.[period] ?? null;
  const own = localDevices.find(device => device.nodeId === draft.local.nodeId);
  const ownTotal = own?.[period] ?? (draft.saved.roles?.hubEnabled ? null : localTotal);
  const hubTotal = draft.saved.roles?.hubEnabled ? localTotal : collect ? ownTotal : null;
  const identity = data?.upstream;
  const hubId = remote?.hubId || identity?.hubId;
  const details = remote?.hubs?.[remote.hubId];
  const url = draft.local.upstreamUrl || '';
  const hostname = URL.canParse(url) && new URL(url).hostname;
  const upstreamName = remote?.hubName || identity?.hubName || details?.nodeName || identity?.nodeName || hostname || 'Upstream Hub';
  const upstreamTargetId = hubId ? 'hub:' + hubId : undefined;
  const upstream = send || stream ? node('root', details?.nodeName || identity?.nodeName || upstreamName, undefined, upstreamTargetId) : undefined;
  if (upstream) {
    upstream.version = details?.version || identity?.version;
    upstream.roles.Hub = remote?.[period] ?? null;
    if (details?.collectorEnabled) upstream.roles.Collector = null;
    const ok = remote?.readOK ?? data?.sendOK;
    upstream.status = ok == null ? undefined : ok ? 'online' : 'offline';
  }
  const pc = node('pc', draft.local.nodeName.trim() || 'This PC', 'pc');
  pc.local = true;
  if (host) pc.roles.Hub = hubTotal;
  if (collect) pc.roles.Collector = ownTotal;
  if (display) pc.roles.Display = stream ? remote?.[period] ?? null : host ? hubTotal : ownTotal;

  const routes = new Map<GraphNode, Edge>();
  function attach(child: GraphNode, parent: GraphNode, upload: Result) {
    (parent.children ??= []).push(child);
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
    if (device.nodeId === draft.local.nodeId) {
      if (collect) {
        pc.roles.Collector = device[period];
        pc.status = device.status;
      }
      return;
    }
    let parent = root;
    // The wire format lists the nearest Hub first.
    for (let i = via.length - 1; i >= 0; i--) {
      const hop = via[i];
      const path = parent.id + '/' + hop;
      let relay = hubs.get(path);
      if (!relay) {
        const info = data?.hubs?.[hop];
        relay = node(path, info?.nodeName || info?.hubName || hop, undefined, 'hub:' + hop);
        relay.version = info?.version;
        relay.roles.Hub = 0;
        if (info?.collectorEnabled) relay.roles.Collector = null;
        if (info?.displaySource) displays.set(relay, info.displaySource);
        hubs.set(path, relay);
        attach(relay, parent, null);
      }
      relay.roles.Hub = (relay.roles.Hub ?? 0) + device[period];
      if (!relay.status || device.status === 'online' || (relay.status === 'offline' && device.status === 'stale')) {
        relay.status = device.status;
      }
      parent = relay;
    }
    const hosted = device.hostedHubId && device.hostedHubId === (via[0] ?? (root === pc ? draft.local.hubId : remote?.hubId));
    const item = hosted
      ? parent
      : node('device:' + device.nodeId, device.nodeName || device.nodeId, undefined, 'node:' + device.nodeId);
    if (hosted && device.nodeName) item.title = device.nodeName;
    item.version ||= device.version;
    item.roles.Collector = device[period];
    if (item !== upstream) item.status = device.status;
    if (!hosted) attach(item, parent, device.status === 'online' ? true : null);
    if (device.displaySource) displays.set(item, device.displaySource);
  }

  for (const device of localDevices) {
    if (host || device.nodeId === draft.local.nodeId) add(device, pc, device.via ?? []);
  }
  if (upstream) {
    for (const device of remote?.devices ?? []) {
      const via = device.via ?? [];
      const localRoute = host && via.at(-1) === draft.local.hubId;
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

  const fleetDevices = fleetStatus?.devices ?? [];
  // Prefer an exact device ID over any alias. The first match wins for each ID.
  const remotes = new Map<string, RemoteDevice>();
  for (const device of fleetDevices) {
    if (!remotes.has(device.id)) remotes.set(device.id, device);
  }
  for (const device of fleetDevices) {
    if (device.nodeId && !remotes.has('node:' + device.nodeId)) remotes.set('node:' + device.nodeId, device);
    if (device.hubId && !remotes.has('hub:' + device.hubId)) remotes.set('hub:' + device.hubId, device);
  }
  const matched = new Set([fleetStatus?.localId]);
  function decorate(item: GraphNode) {
    if (!item.local) {
      const info = item.targetId && remotes.get(item.targetId);
      if (info) {
        matched.add(info.id);
        item.remote = info;
        if (info.state === 'ready') {
          item.edit = 'remote';
          item.title = info.name || item.title;
          item.status = 'online';
          const saved = configuration?.(info.id);
          if (saved && saved.instance === info.instance) {
            item.title = saved.nodeName || item.title;
            if (saved.collectorEnabled) item.roles.Collector ??= null;
            else delete item.roles.Collector;
            if (saved.hubEnabled) item.roles.Hub ??= null;
            else delete item.roles.Hub;
            const route = routes.get(item);
            const reading = saved.displayEnabled && saved.displaySource === 'Hub';
            if (saved.displayEnabled) item.roles.Display = reading
              ? route?.parent.roles.Hub ?? null : item.roles.Hub ?? item.roles.Collector ?? null;
            else delete item.roles.Display;
            if (route) {
              route.upload = saved.upstreamEnabled ? route.upload ?? null : undefined;
              route.stream = reading ? route.stream ?? null : undefined;
            }
          }
        } else if (info.state === 'offline') item.status = 'offline';
      }
    }
    if (item.children) for (let i = 0; i < item.children.length; i++) decorate(item.children[i]);
  }
  decorate(pc);
  if (upstream) decorate(upstream);

  const edges: Edge[] = [];
  routes.forEach(edge => {
    if (edge.upload !== undefined || edge.stream !== undefined) edges.push(edge);
  });
  if (upstream) {
    edges.push({
      child: pc, parent: upstream, offset: 0,
      upload: send ? data?.sendOK ?? null : undefined,
      stream: stream ? remote?.readOK ?? null : undefined,
    });
  }

  // The two Hubs' branches grow away from their shared link.
  const pcOnRight = upstream && (stream || !!upstream.children);
  const first = pcOnRight && upstream ? upstream : pc;
  const second = pcOnRight ? pc : upstream;
  const layout = placeNodes(first, second, routes);
  const { nodes } = layout;
  let height = layout.height;
  // A sender may have no usage history or subscription. Fleet reports identity
  // but no parent, so do not invent a route for these devices.
  for (const device of fleetDevices) {
    if (matched.has(device.id) || device.state === 'offline') continue;
    const item = node(device.id, device.name || device.id, undefined, device.id);
    if (device.hubId) item.roles.Hub = null;
    decorate(item);
    item.y = height + 18;
    height = item.y + cardHeight(item);
    nodes.push(item);
  }
  return { ...layout, edges, upstreamName, height };
}

function placeNodes(first: GraphNode, second: GraphNode | undefined, routes: Map<GraphNode, Edge>) {
  // Assign adjacent, non-overlapping vertical bands to sibling subtrees.
  const nodes: GraphNode[] = [];
  let left = 0;
  let right = 0;
  function place(item: GraphNode, level: number, direction: number, top: number): number {
    left = Math.min(left, level);
    right = Math.max(right, level);
    item.x = level * column;
    let height = 0;
    const count = item.children?.length ?? 0, ownHeight = cardHeight(item);
    const step = count > 1 ? Math.min(36, (ownHeight - 32) / (count - 1)) : 0;
    for (let index = 0; index < count; index++) {
      const child = item.children![index];
      routes.get(child)!.offset = (index - (count - 1) / 2) * step;
      if (height) height += 18;
      height += place(child, level + direction, direction, top + height);
    }
    height = Math.max(ownHeight, height);
    item.y = top + (height - ownHeight) / 2;
    nodes.push(item);
    return height;
  }
  const firstHeight = place(first, 0, -1, 0);
  const secondHeight = second ? place(second, 1, 1, 0) : 0;
  const height = Math.max(firstHeight, secondHeight);
  for (const item of nodes) {
    item.y += (height - (item.x > 0 ? secondHeight : firstHeight)) / 2;
    item.x -= left * column;
  }
  return { nodes, width: (right - left) * column + cardWidth, height };
}

// The coordinator's device IDs stay fixed when the viewer changes. Never use
// a card's position or display name to address a settings or update request.
function sharedGraph(fleet: RemoteConfigStatus, period: TokenPeriod, data?: Connection) {
  const cards = new Map<string, GraphNode>();
  const routes = new Map<GraphNode, Edge>();
  const devices = [...fleet.devices ?? []].sort((a, b) => a.id.localeCompare(b.id, 'en'));
  for (const device of devices) {
    const local = device.id === fleet.localId;
    const card = node(local ? 'pc' : device.id, device.name || device.id,
      local ? 'pc' : device.state === 'ready' ? 'remote' : undefined, device.id);
    card.local = local;
    if (!local) card.remote = device;
    card.status = device.state === 'offline' ? 'offline' : 'online';
    card.version = device.version;
    if (device.hubId) card.roles.Hub = fleet.totals?.[device.id]?.[period] ?? null;
    if (device.route?.collector) {
      card.roles.Collector = fleet.totals?.['node:' + device.nodeId]?.[period] ?? null;
    }
    if (local && !fleet.totals) {
      const own = data?.localDevices?.find(d => d.nodeId === device.nodeId);
      if (device.route?.collector) card.roles.Collector = own?.[period] ?? null;
      if (device.hubId) {
        const key = { todayTokens: 'localTodayTokens', monthTokens: 'localMonthTokens', allTimeTokens: 'localAllTimeTokens' } as const;
        card.roles.Hub = data?.[key[period]] ?? (data?.source === 'Local' ? data[period] : null);
      }
    }
    cards.set(device.id, card);
  }
  const root = cards.get(fleet.root!)!;
  for (const device of devices) {
    const card = cards.get(device.id)!;
    const route = device.route;
    if (!route) continue;
    const parent = route.parent && cards.get(route.parent);
    const online = card.status === 'online';
    if (route.display) {
      card.roles.Display = route.stream
        ? online && parent ? parent.roles.Hub ?? null : null
        : card.roles.Hub ?? card.roles.Collector ?? null;
    }
    if (!parent || card === root) continue;
    (parent.children ??= []).push(card);
    routes.set(card, { child: card, parent, offset: 0,
      upload: route.upload ? card.local ? data?.sendOK ?? null : online ? true : null : undefined,
      stream: route.stream ? card.local ? data?.readOK ?? null : online ? true : null : undefined });
  }
  const layout = placeNodes(root, undefined, routes);
  const placed = new Set(layout.nodes);
  for (const item of cards.values()) {
    if (placed.has(item)) continue;
    item.y = layout.height + 18;
    layout.height = item.y + cardHeight(item);
    layout.nodes.push(item);
  }
  const edges = Array.from(routes.values()).filter(e => placed.has(e.child) &&
    (e.upload !== undefined || e.stream !== undefined));
  return { ...layout, edges, upstreamName: data?.upstream?.nodeName ?? '' };
}
