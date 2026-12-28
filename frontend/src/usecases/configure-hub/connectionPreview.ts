import type { Connection } from '@bindings/token-monitor-turzx/internal/usage/models';
import type { Overview, RemoteConfigView } from '@bindings/token-monitor-turzx/internal/fleet/models';
import { connectionGraph, type TokenPeriod } from './connectionGraph';
import type { Draft } from './SettingsDraft';

const top = 'Home-Mini';
const relay = 'ZRFG067961';
const desktop = { kind: 'desktop', collectorEnabled: true, collectLimits: true, hubEnabled: false,
  displayEnabled: true, displaySource: 'Hub', upstreamEnabled: true, upstreamTokenSet: true, upstreamReadSet: true };
const hub = { hubEnabled: true, hubListen: '0.0.0.0:17321', hubIngestTokenSet: true, hubReadTokenSet: true };
const home = { ...desktop, upstreamUrl: 'http://home-mini:17321' };
const work = { ...desktop, upstreamUrl: 'http://zrfg067961:17321' };
const settings: Record<string, RemoteConfigView> = {
  [top]: { ...desktop, ...hub, targetId: top, instance: top, nodeName: top, nodeId: top, hubId: top,
    displaySource: 'Local', upstreamEnabled: false },
  [relay]: { ...home, ...hub, targetId: relay, instance: relay, nodeName: relay, hubId: relay },
  ZRFG066335: { ...work, targetId: 'ZRFG066335', instance: 'ZRFG066335', nodeName: 'ZRFG066335' },
  ZRFG060827: { ...work, targetId: 'ZRFG060827', instance: 'ZRFG060827', nodeName: 'ZRFG060827' },
  'HOME-MAIN': { ...home, targetId: 'HOME-MAIN', instance: 'HOME-MAIN', nodeName: 'HOME-MAIN' },
  'home-ubuntu': { ...home, targetId: 'home-ubuntu', instance: 'home-ubuntu', nodeName: 'home-ubuntu',
    kind: 'agent', displayEnabled: false },
};
const zero = { todayTokens: 0, monthTokens: 0, allTimeTokens: 0, status: 'online', displaySource: 'parent' };
const snapshot: Connection = {
  source: 'Local', readOK: true, listenOK: true, sendOK: true, collectOK: true, hubId: top,
  todayTokens: 64490000, monthTokens: 186000000, allTimeTokens: 720000000,
  devices: [
    { ...zero, nodeId: top, nodeName: top, todayTokens: 4240000, monthTokens: 16000000, allTimeTokens: 70000000 },
    { ...zero, nodeId: relay, nodeName: relay, via: [relay], hostedHubId: relay,
      todayTokens: 60250000, monthTokens: 170000000, allTimeTokens: 650000000 },
    { ...zero, nodeId: 'ZRFG066335', nodeName: 'ZRFG066335', via: [relay] },
    { ...zero, nodeId: 'ZRFG065603', nodeName: 'ZRFG065603', via: [relay], status: 'offline', version: '2.0.18' },
    { ...zero, nodeId: 'ZRFG060827', nodeName: 'ZRFG060827', via: [relay] },
    { ...zero, nodeId: 'HOME-MAIN', nodeName: 'HOME-MAIN' },
    { ...zero, nodeId: 'home-ubuntu', nodeName: 'home-ubuntu', displaySource: '' },
  ],
};

export function connectionPreview(draft: Draft, period: TokenPeriod) {
  const localId = new URLSearchParams(location.search).get('pc') ?? top;
  const local = settings[localId];
  const root = { ...draft, local: settings[top], saved: { ...draft.saved, source: 'Local',
    roles: { ...draft.saved.roles, hubEnabled: true } } };
  const graph = connectionGraph(root, period, snapshot);
  for (const item of graph.nodes) {
    const config = settings[item.title];
    if (!config) continue;
    item.local = item.title === localId;
    item.id = item.local ? 'pc' : item.title;
    item.edit = item.local ? 'pc' : 'remote';
    item.version = '2.0.26';
    if (!item.local) item.remote = { id: item.title, name: item.title, kind: config.kind, state: 'ready' };
  }
  const candidate = { role: 'desktop', version: '2.0.26', supported: true, state: 'ready' };
  const view: Overview = { localId, access: 'admin', plan: 'preview', version: '2.0.27', devices: [
    { ...candidate, id: 'HOME-MAIN', name: 'HOME-MAIN', instance: 'HOME-MAIN', depth: 1 },
    { ...candidate, id: 'ZRFG066335', name: 'ZRFG066335', instance: 'ZRFG066335', depth: 2 },
  ] };
  return { graph, view, settings, snapshot, draft: { ...draft, local, saved: { ...draft.saved, source: local.displaySource! } } };
}
