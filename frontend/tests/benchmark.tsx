// npm run bench. Measures pure computations and React rendering, excluding I/O, layout and paint.
import { performance } from 'node:perf_hooks';
import type { ReactNode } from 'react';
import { renderToString } from 'react-dom/server';
import { MantineProvider } from '@mantine/core';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render } from '@testing-library/react';
import { it, vi } from 'vitest';
import { localDate } from '../src/features/analytics/metrics';
import { useUpdates } from '../src/features/updates/queries';
import { ExitProvider } from '../src/shared/ExitContext';
import { barsOf, byDay, compare, dayOf, group, groupBars, initialView, readHistory, sum, type Range } from '../src/usecases/analyze-usage/usage';
import { UsageDashboard } from '../src/usecases/analyze-usage/UsageDashboard';
import { SettingsDraftProvider, type Draft } from '../src/usecases/configure-hub/SettingsDraft';
import { BackgroundOperation } from '../src/usecases/configure-hub/BackgroundOperation';
import { ConnectionSettings, NotificationSettings, WidgetSettings } from '../src/usecases/configure-hub/ConfigureHub';
import { connectionGraph } from '../src/usecases/configure-hub/connectionGraph';
import { NetworkMap } from '../src/usecases/configure-hub/NetworkMap';
import { NodeUpdate, nodeVersions } from '../src/usecases/configure-hub/NodeUpdate';
import type { Overview } from '@bindings/token-monitor-turzx/internal/fleet/models';
import { DisplayEditor } from '../src/usecases/configure-hub/DisplayEditor';
import { UsageLimitSelect } from '../src/usecases/show-usage/UsageLimitSelect';
import { DesktopWidget } from '../src/usecases/desktop-widget/DesktopWidget';
import { TrayPopover } from '../src/usecases/tray-summary/TrayPopover';
import { UpdateApp } from '../src/usecases/update-app/UpdateApp';
import { UpdateFooter } from '../src/usecases/update-app/UpdateFooter';

vi.mock('@tanstack/react-router', () => ({ Link: 'a' }));
vi.mock('@wailsio/runtime', () => ({ Events: { On: () => () => {} } }));
vi.mock('@bindings/token-monitor-turzx/internal/settings/service', () => ({ HubAccess: vi.fn(), TestConnection: vi.fn() }));
vi.mock('@bindings/token-monitor-turzx/internal/fleet/service', () => ({ CopyRemoteConnectionString: vi.fn(), TestRemoteConnection: vi.fn() }));

function Updates() {
  const updates = useUpdates(true);
  return <><UpdateApp updates={updates} /><UpdateFooter version="2.0.0" desktop updates={updates} /></>;
}

function measure(name: string, run: () => unknown) {
  const median = (xs: number[]) => xs.sort((a, b) => a - b)[Math.floor(xs.length / 2)];
  for (let i = 0; i < 5; i++) run();
  const times = Array.from({ length: 21 }, () => {
    const start = performance.now();
    run();
    return performance.now() - start;
  });
  // A separate sample after GC estimates temporary JS heap growth, not RSS or retained size.
  const heap = Array.from({ length: 5 }, () => {
    global.gc!();
    const before = process.memoryUsage().heapUsed;
    run();
    return process.memoryUsage().heapUsed - before;
  });
  console.log(name, median(times).toFixed(4), median(heap));
}

const devices = (n: number) => Array.from({ length: n }, (_, i) => ({
  nodeId: 'pc-' + i, nodeName: 'PC ' + i, via: ['hub-' + i % 4], status: 'online',
  todayTokens: 10000, monthTokens: 200000, allTimeTokens: 2000000, todayCostUsd: 1, monthCostUsd: 20, allTimeCostUsd: 200,
  lastSeenAt: '2026-01-01T00:00:00Z', updatedAt: '2026-01-01T00:00:00Z',
}));
const roles = { nodeName: 'Desktop', collectorEnabled: true, displayEnabled: true, hubEnabled: true };
const saved = { source: 'Local', roles, generation: 1, limitStyle: 'gauges', presentation: {},
  cycleSeconds: 30, serviceCycleSeconds: 15, awayMinutes: 10 };
function connection(count: number) {
  const nodes = devices(count);
  return {
    data: { source: 'Local', devices: nodes, hubId: 'home', readOK: true, collectOK: true, sendOK: null, listenOK: true,
      todayTokens: 10000, monthTokens: 200000, allTimeTokens: 2000000 },
    fleet: { localId: 'local', access: 'admin', devices: nodes.map(({ nodeId, nodeName }) =>
      ({ id: 'node:' + nodeId, nodeId, name: nodeName, kind: 'agent', state: 'ready' })) },
  };
}

it('reports medians in milliseconds and bytes per operation', () => {
  const today = dayOf(localDate(new Date())), first = today - 729;
  const nodes = devices(20), tools = ['codex', 'claude', 'gemini', 'cursor', 'copilot'];
  const dates = Array.from({ length: 730 }, (_, i) => new Date((first + i) * 864e5).toISOString().slice(0, 10));
  const history = {
    dates, devices: nodes.map(n => n.nodeId), tools, models: Array.from({ length: 10 }, (_, i) => 'model-' + i),
    rows: nodes.flatMap((_, device) => dates.flatMap((_, day) => Array.from({ length: 10 }, (_, i) =>
      [day, device, i % 5, i, 0, 1000 + day, 200, 50, 10, 70, 0, (day + i) / 1000]))),
  };
  console.log(process.version, 'case median_ms median_heap_growth_bytes');
  const decode = () => readHistory(history, nodes, 'root');
  const rows = decode(), range: Range = [today - 29, today], bars = barsOf(range);
  measure('decode-146000', decode);
  measure('total-all', () => sum(group(rows, 'tool', [first, today], {})));
  measure('activity', () => byDay(rows, {}));
  measure('bars-30d', () => groupBars(rows, 'tool', bars, {}));
  measure('compare-30d', () => compare(rows, initialView, range, first, 'model', { tool: 'codex' }));
  for (const n of [20, 1000]) {
    const { data, fleet } = connection(n);
    const draft = { local: roles, saved } as Draft;
    measure('graph-' + n, () => connectionGraph(draft, 'todayTokens', data, fleet));
    const nodes = connectionGraph(draft, 'todayTokens', data, fleet).nodes;
    const view: Overview = { ...fleet, version: '2.0.1', plan: 'bench', devices: fleet.devices.map(device =>
      ({ ...device, version: '2.0.0', role: 'Collector', depth: 1, supported: true, instance: 'one' })) };
    measure('updates-' + n, () => nodeVersions(nodes, view));
  }

  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, gcTime: Infinity } } });
  const { data, fleet } = connection(20);
  const tray = { ready: true, todayTokens: 10000, todayCostUsd: 5, monthCostUsd: 100, onlineNodes: 20, totalNodes: 20 };
  const plans = tools.map(provider => ({ provider, plan: 'Pro', windows: [
    { name: 'Session', label: 'Session', key: provider, shown: true, remainingPercent: 75, percentText: '75%', resetText: '1h' },
  ] }));
  client.setQueryData(['settings'], saved);
  client.setQueryData(['connection', 1], data);
  client.setQueryData(['remote-config', 'status'], fleet);
  client.setQueryData(['analytics', 'dashboard'], { ready: true, history, devices: nodes, hubId: 'root' });
  client.setQueryData(['analytics', 'widget'], { tray, plans, nodes });
  client.setQueryData(['analytics'], { tray, notifications: [] });
  client.setQueryData(['display', 'limits'], plans);
  client.setQueryData(['app', 'background'], { mode: 'tray', status: 'running' });
  client.setQueryData(['updates', 'network'], { ...fleet, version: '2.0.1' });
  client.setQueryData(['updates', 'status'], { phase: 'ready', available: true, version: '2.0.1' });
  const screens: Record<string, ReactNode> = {
    Dashboard: <UsageDashboard />, Connection: <ConnectionSettings />, USB: <DisplayEditor />, Limits: <UsageLimitSelect />,
    Widget: <DesktopWidget />, WidgetSettings: <WidgetSettings />, Notifications: <NotificationSettings />,
    General: <BackgroundOperation />, Tray: <TrayPopover />, Updates: <Updates />,
  };
  for (const [name, screen] of Object.entries(screens)) {
    const view = <QueryClientProvider client={client}><MantineProvider env="test">
      <ExitProvider><SettingsDraftProvider>{screen}</SettingsDraftProvider></ExitProvider>
    </MantineProvider></QueryClientProvider>;
    measure('React-' + name, () => renderToString(view));
  }

  // Exercise the mounted components in jsdom. Each pair returns to the starting state.
  vi.stubGlobal('ResizeObserver', class { observe() {} disconnect() {} });
  const graph = connectionGraph({ local: roles, saved } as Draft, 'todayTokens', data, fleet);
  const versions = nodeVersions(graph.nodes);
  const map = render(<MantineProvider env="test"><NetworkMap graph={graph} onSelect={() => {}} header={null}
    renderUpdate={(item, index) => <NodeUpdate name={item.title} device={versions[index]} busy={false} start={() => {}} />} />
  </MantineProvider>);
  const viewport = map.getByLabelText('Device network');
  measure('DOM-zoom-pair', () => {
    fireEvent.wheel(viewport, { deltaY: -60 });
    fireEvent.wheel(viewport, { deltaY: 60 });
  });
  map.unmount();
  vi.unstubAllGlobals();
  const dashboard = render(<QueryClientProvider client={client}><MantineProvider env="test">
    <UsageDashboard />
  </MantineProvider></QueryClientProvider>);
  const by = dashboard.getByLabelText('View by');
  const toolsButton = by.querySelectorAll('button')[0], modelsButton = by.querySelectorAll('button')[1];
  measure('DOM-view-pair', () => {
    fireEvent.click(modelsButton);
    fireEvent.click(toolsButton);
  });
  const column = dashboard.getByLabelText('Usage over time').querySelector('button')!;
  measure('DOM-hover-pair', () => {
    fireEvent.pointerOver(column);
    fireEvent.pointerOut(column);
  });
  dashboard.unmount();
  client.clear();
}, 120_000);
