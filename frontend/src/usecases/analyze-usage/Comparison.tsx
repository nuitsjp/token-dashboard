import { useState } from 'react';
import type { NodeSummary } from '@bindings/token-monitor-turzx/internal/usage/models';
import { formatCost, formatTokens, hubGroups } from '../../features/analytics/metrics';
import styles from './Dashboard.module.css';

type Props = {
  devices: NodeSummary[];
  visible: NodeSummary[];
  root: string;
  selectHub: (id: string) => void;
  selectDevice: (id: string) => void;
};

function amount(cost: number, tokens: number) {
  return <td><b>{formatCost(cost)}</b><small>{formatTokens(tokens)} tokens</small></td>;
}

function lastSeen(at: string) {
  return !at || at.startsWith('0001-') ? 'Unknown' :
    new Date(at).toLocaleString('en-US', { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' });
}

export function Comparison({ devices, visible, root, selectHub, selectDevice }: Props) {
  const [mode, setMode] = useState<'devices' | 'hubs'>('devices');
  const hubs = !!root && mode === 'hubs';
  const groups = hubGroups(devices, root);
  const nodes = [...visible].sort((a, b) => b.todayCostUsd - a.todayCostUsd || a.nodeId.localeCompare(b.nodeId));
  return <section className={styles.panel} aria-label="Nodes topology">
    <div className={styles.panelHead}>
      <h3>{hubs ? 'Incoming hubs' : 'Devices'} <span className={styles.count}>{hubs ? groups.length : nodes.length}</span></h3>
      {root && <div className={styles.segment} role="group" aria-label="Compare by">
        <button aria-pressed={!hubs} onClick={() => setMode('devices')}>Devices</button>
        <button aria-pressed={hubs} onClick={() => setMode('hubs')}>Hubs</button>
      </div>}
    </div>
    {hubs && <p className={styles.note}>All devices grouped by the last hop into {root}. Each device is counted once.</p>}
    {!nodes.length && !hubs ? <p className={styles.empty}>No devices have reported yet.</p> :
      <div className={styles.tableWrap}>
        <table className={styles.compare}>
          <thead>
            <tr>
              <th>{hubs ? 'Hub' : 'Device'}</th>
              <th>{hubs ? 'Devices' : 'Route'}</th>
              <th>{hubs ? 'Online' : 'Last seen'}</th>
              <th aria-sort="descending">Today ↓</th><th>This month</th><th>All time</th>
            </tr>
          </thead>
          <tbody>
            {hubs ? groups.map(row => <tr key={row.id}>
              <td><button className={styles.drill} aria-label={'Analyze hub ' + row.id} onClick={() => {
                selectHub(row.id);
                setMode('devices');
              }}>{row.id}{row.id === root && ' · Direct'}</button></td>
              <td>{row.count}</td>
              <td>{row.online} / {row.count}</td>
              {amount(row.todayCostUsd, row.todayTokens)}
              {amount(row.monthCostUsd, row.monthTokens)}
              {amount(row.allTimeCostUsd, row.allTimeTokens)}
            </tr>) : nodes.map(node => <tr key={node.nodeId}>
              <td>
                {root ? <button className={styles.drill} onClick={() => selectDevice(node.nodeId)}
                  aria-label={'Analyze device ' + node.nodeId}>{node.nodeName || node.nodeId}</button>
                  : <b>{node.nodeName || node.nodeId}</b>}
                {!!node.nodeName && node.nodeName !== node.nodeId && <small>{node.nodeId}</small>}
              </td>
              <td>{node.via?.join(' → ') || 'Direct'}</td>
              <td><span className={styles.status} data-status={node.status}>{node.status}</span>
                <small title={node.timezone}>{lastSeen(node.lastSeenAt)}</small></td>
              {amount(node.todayCostUsd, node.todayTokens)}
              {amount(node.monthCostUsd, node.monthTokens)}
              {amount(node.allTimeCostUsd, node.allTimeTokens)}
            </tr>)}
          </tbody>
        </table>
      </div>}
  </section>;
}
