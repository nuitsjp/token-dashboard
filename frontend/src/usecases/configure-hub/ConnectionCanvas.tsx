import { useRef, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { Alert, Badge, Button, SegmentedControl, Text } from '@mantine/core';
import type { RemoteConfigStatus } from '@bindings/token-monitor-turzx/internal/fleet/models';
import { useConnection } from '../../features/analytics/queries';
import { remoteConfigDeviceKey, useRemoteConfig, useRemoteConfigStatus } from '../../features/remote-config/queries';
import { ErrorNotice } from '../../shared/ErrorNotice';
import { NodeSettings } from './NodeSettings';
import { ConnectionStatus, ReplayFlow } from './ConnectionFlow';
import { useDeviceUpdate } from '../../features/updates/queries';
import { useExit } from '../../shared/ExitContext';
import { NodeUpdate, nodeVersion } from './NodeUpdate';
import { NetworkMap } from './NetworkMap';
import { connectionGraph, type GraphNode, type TokenPeriod } from './connectionGraph';
import { useSettingsDraft, type Draft } from './SettingsDraft';
import flow from './ConnectionFlow.module.css';
import styles from './ConnectionCanvas.module.css';

function remoteBlockReason(node: GraphNode, status?: RemoteConfigStatus) {
  if (node.remote?.state === 'conflict') {
    return { badge: 'ID conflict', message: 'Multiple devices share this ID. Resolve the duplicate ID on the devices.' };
  }
  // A legacy Hub may carry usage without a fleet session.
  if (node.remote?.state === 'offline' || node.status === 'offline' ||
    (status?.access === 'offline' && node.status !== 'online')) {
    return { badge: 'Offline', message: 'This device is offline. Reconnect it to edit its settings.' };
  }
  if (node.remote?.state !== 'ready') {
    return { badge: 'Unsupported', message: 'This device does not support remote configuration.' };
  }
}

function RemoteInspector({ node, status, query, onBack }: {
  query: ReturnType<typeof useRemoteConfig>;
  node: GraphNode; status?: RemoteConfigStatus; onBack: () => void;
}) {
  const blocked = remoteBlockReason(node, status);
  if (!blocked && query.data) {
    return <NodeSettings view={query.data} onBack={onBack} />;
  }
  return <div className={styles.fields}>
    {blocked ? <>
      <Badge variant="light" color={blocked.badge === 'Offline' ? 'gray' : 'yellow'} w="fit-content">{blocked.badge}</Badge>
      <Text size="sm">{blocked.message}</Text>
    </> : query.isError ? <>
      <ErrorNotice error={query.error} />
      <Button variant="light" onClick={() => void query.refetch()}>Retry</Button>
    </> : <Text size="sm" c="dimmed">Loading device settings…</Text>}
    {node.id === 'root' && (blocked || query.isError) &&
      <Text size="sm">Check or change the upstream connection under This PC → Usage upload.</Text>}
    <Button variant="light" onClick={onBack}>Back to this PC</Button>
  </div>;
}

const periods = [
  { value: 'todayTokens', label: 'DAY' },
  { value: 'monthTokens', label: 'MONTH' },
  { value: 'allTimeTokens', label: 'TOTAL' },
];

function Canvas({ draft }: { draft: Draft }) {
  const query = useConnection(draft.saved.generation, true);
  const fleetQuery = useRemoteConfigStatus(true);
  const { network, start, busy } = useDeviceUpdate();
  const { dirty } = useExit();
  const view = network.data;
  const [period, setPeriod] = useState<TokenPeriod>('todayTokens');
  const data = !query.isError && query.data?.source === draft.saved.source ? query.data : undefined;
  const map = useRef<HTMLDivElement>(null);
  const [selected, setSelected] = useState<{ id: string; target?: string }>({ id: 'pc' });
  const client = useQueryClient();
  const graph = connectionGraph(draft, period, data, fleetQuery.data,
    id => client.getQueryData(remoteConfigDeviceKey(id)));
  const versions = new Map(graph.nodes.map(item => [item, nodeVersion(item, view)]));
  const pc = graph.nodes.find(node => node.local)!;
  const active = graph.nodes.find(node => node.id === selected.id)
    ?? graph.nodes.find(node => selected.target && node.remote?.id === selected.target) ?? pc;
  const device = active.remote;
  const remote = useRemoteConfig(device?.id, device?.instance, !active.local && !remoteBlockReason(active, fleetQuery.data));
  const back = () => setSelected({ id: 'pc' });
  const header = <>
    <h2>Connection settings</h2>
    <SegmentedControl aria-label="Token period" size="xs" radius="md" withItemsBorders={false}
      className={styles.period} data={periods} value={period} onChange={value => setPeriod(value as TokenPeriod)} />
    <span>{data?.readOK === false && data[period] != null
      ? 'Last known usage' : 'Tokens'}</span>
    <span className={flow.hint}>Scroll to zoom · Drag to pan</span>
    <ReplayFlow map={map} />
  </>;

  const inspectorLabel = active.local ? 'This PC' : 'Remote device';
  const panelSubtitle = active.remote?.kind === 'agent' ? 'Remote agent' : inspectorLabel;
  return <section className={flow.flow + ' ' + styles.canvas} aria-label="Connection settings">
    <div className={styles.layout}>
      <div className={styles.diagram}>
        <div ref={map} className={flow.map + ' ' + styles.map}>
          <NetworkMap graph={graph} onSelect={node => setSelected({ id: node.id, target: node.remote?.id })} selected={active.id}
            header={header}
            renderUpdate={item => <NodeUpdate name={item.title} device={versions.get(item)!}
              busy={busy || dirty || network.isError || !!view?.job?.running}
              start={(device, version) => start.mutate({ id: device.id, plan: device.plan, version })} />} />
        </div>
        {Array.from(versions, ([item, device]) => device.reason && <Alert key={item.id}
          color={device.state === 'failed' ? 'red' : 'yellow'} title={item.title}>{device.reason}</Alert>)}
        {start.error && <ErrorNotice error={start.error} />}
        <ConnectionStatus draft={draft} data={data} failed={query.isError} />
      </div>
      <aside className={styles.inspector} aria-label={inspectorLabel}>
        <div className={styles.panelHeader}>
          <small>{panelSubtitle}</small><h3>{active.title}</h3>
        </div>
        {active.local ? <NodeSettings view={draft.local} local={draft} />
          : <RemoteInspector key={active.remote?.id ?? active.targetId ?? active.id}
            node={active} status={fleetQuery.data} query={remote} onBack={back} />}
      </aside>
    </div>
  </section>;
}

export function ConnectionCanvas() {
  const draft = useSettingsDraft();
  return draft && <Canvas draft={draft} />;
}
