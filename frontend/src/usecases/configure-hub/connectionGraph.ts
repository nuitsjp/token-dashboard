import type { Connection } from '@bindings/token-monitor-turzx/internal/usage/models';
import type { Draft } from './SettingsDraft';

export type EditTarget = 'pc' | 'server' | 'read' | 'send';
export type GraphNode = {
  id: string;
  kind: 'pc' | 'devices' | 'hub' | 'screen';
  title: string;
  detail?: string;
  status?: string;
  tokens?: number | null;
  edit?: EditTarget;
  children: GraphNode[];
  result?: boolean | null;
  x: number;
  y: number;
};

export const cardWidth = 164;
export const cardHeight = 68;
const column = cardWidth + 46;
const row = cardHeight + 11;

export function connectionGraph(draft: Draft, data: Connection | undefined, example: boolean) {
  const { hubEnabled: host, collectorEnabled: collect, upstreamEnabled: send, sameHub } = draft;
  const remote = draft.source === 'Hub';
  const split = remote && send && !sameHub;
  const ownServer = host && remote;
  const mine = !ownServer && (!remote || (send && sameHub && collect));
  const total = example ? mine ? 200 : 80 : data?.todayTokens;
  const node = (id: string, kind: GraphNode['kind'], title: string, edit?: EditTarget): GraphNode =>
    ({ id, kind, title, edit, children: [], x: 0, y: 0 });
  const hub = node('root', 'hub', remote ? split ? 'Display Hub' : 'Hub' : 'Built-in Hub', remote ? 'read' : 'server');
  hub.detail = remote ? data?.hubId : draft.hubId;
  hub.tokens = total;
  hub.result = data?.readOK;
  const screen = node('screen', 'screen', 'On screen');
  screen.tokens = total;
  screen.children.push(hub);
  const pc = ownServer ? node('pc', 'hub', 'Built-in Hub', 'server')
    : node('pc', 'pc', !collect && send && remote ? 'Stored usage' : 'This PC', 'pc');
  pc.detail = ownServer ? draft.hubId : remote && !send ? 'Not sending' :
    !collect ? 'Not collecting' : draft.nodeName || draft.nodeId;
  pc.result = collect && data?.collectOK === false ? false : remote ? data?.sendOK : data?.collectOK;
  const target = node('send', 'hub', 'Upstream Hub', 'send');
  target.detail = data?.sendOK == null ? 'Send only' : data.sendOK ? 'Sent' : 'Send failed';

  // A branch is identified by its path to the display Hub. Via is ordered from device to root.
  const branches = new Map<string, GraphNode>();
  const devices = data?.devices ?? [];
  let placedPC = false;
  for (const device of devices) {
    let parent = hub;
    for (const hop of [...(device.via ?? [])].reverse()) {
      const path = parent.id + '/' + hop;
      let branch = branches.get(path);
      if (!branch) {
        branch = !placedPC && ownServer && sameHub && send && hop === draft.hubId ? pc : node(path, 'hub', 'Relay Hub');
        branch.detail = hop;
        if (branch === pc) placedPC = true;
        parent.children.push(branch);
        branches.set(path, branch);
      }
      branch.tokens = (branch.tokens ?? 0) + device.todayTokens;
      if (branch !== pc && data?.readOK && device.status === 'online') branch.result = true;
      parent = branch;
    }
    const local = mine && device.nodeId === draft.nodeId;
    const item = local ? pc : node('device:' + device.nodeId, 'devices', device.nodeName || device.nodeId);
    item.tokens = device.todayTokens;
    item.status = device.status;
    if (local) {
      placedPC = true;
      item.detail = device.nodeName || device.nodeId;
    }
    if (!local || !collect) {
      item.result = !remote && data?.listenOK === false ? false : data?.readOK && device.status === 'online' ? true : null;
    }
    parent.children.push(item);
  }
  if (!devices.length && data?.readOK) hub.detail = [hub.detail, 'No devices'].filter(Boolean).join(' · ');
  if (example) {
    const sample = node('example', 'devices', 'Example device');
    sample.tokens = 80;
    if (mine) pc.tokens = 120;
    hub.children.push(sample);
  }
  // Keep the editable local role even before its first upload or when its destination differs.
  const extra: GraphNode[] = [];
  if (split) {
    target.children.push(pc);
    extra.push(target);
  } else if (!placedPC) {
    if (remote ? send : collect) hub.children.unshift(pc);
    else extra.push(pc);
  }
  if (!remote && send) extra.push(target);

  const nodes: GraphNode[] = [];
  const edges: { from: GraphNode; to: GraphNode; result: GraphNode['result'] }[] = [];
  let rows = 0;
  let depth = 0;
  function place(item: GraphNode, level: number) {
    depth = Math.max(depth, level);
    item.x = -level * column;
    const first = rows;
    for (const child of item.children) {
      place(child, level + 1);
      edges.push({ from: child, to: item, result: child.result });
    }
    if (!item.children.length) rows++;
    item.y = (first + rows - 1) * row / 2;
    nodes.push(item);
  }
  for (const item of extra) place(item, item === pc ? 2 : split ? 1 : 0);
  place(screen, 0);
  if (!remote && send) edges.push({ from: hub, to: target, result: data?.sendOK });
  for (const item of nodes) item.x += depth * column;
  return { nodes, edges, width: depth * column + cardWidth, height: (rows - 1) * row + cardHeight };
}
