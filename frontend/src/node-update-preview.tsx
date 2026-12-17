import { useState } from 'react';
import { createRoot } from 'react-dom/client';
import { MantineProvider, Alert } from '@mantine/core';
import '@mantine/core/styles.css';
import './style.css';
import { NetworkMap } from './usecases/configure-hub/NetworkMap';
import { NodeUpdate, type NodeVersion } from './usecases/configure-hub/NodeUpdate';
import { connectionGraph } from './usecases/configure-hub/connectionGraph';
import type { Draft } from './usecases/configure-hub/SettingsDraft';
import styles from './usecases/configure-hub/ConnectionFlow.module.css';

const target = '1.5.0';
const graph = connectionGraph({
  nodeName: 'Studio', nodeId: 'studio', displayEnabled: true, source: 'Hub', saved: {},
} as Draft, {
  source: 'Hub', hubId: 'home', hubName: 'Home Hub', readOK: true, collectOK: null,
  sendOK: null, listenOK: null, todayTokens: 837000,
  devices: [
    { nodeId: 'linux', nodeName: 'Linux', status: 'online', via: ['Office Hub'], todayTokens: 681000 },
    { nodeId: 'laptop', nodeName: 'Laptop', status: 'online', todayTokens: 156000 },
    { nodeId: 'spare', nodeName: 'Spare', status: 'offline', todayTokens: 0 },
  ],
});
const initial: NodeVersion[] = [
  { id: 'pc', instance: 'a', version: target, state: 'current' },
  { id: 'hub:home', instance: 'b', version: '1.4.1', state: 'ready' },
  { id: 'hub:Office Hub', instance: 'c', version: '1.4.0', state: 'ready' },
  { id: 'node:linux', instance: 'd', version: '1.3.2', state: 'ready' },
  { id: 'node:laptop', instance: 'e', version: '1.4.0', state: 'ready' },
];
function Preview() {
  const [devices, setDevices] = useState(initial);
  const [selected, select] = useState('pc');
  const busy = devices.some(d => ['updating', 'restarting'].includes(d.state));
  function start(device: NodeVersion, version: string) {
    function change(state: string) {
      setDevices(current => current.map(d => d.id === device.id ?
        { ...d, state, version: state === 'updated' ? version : d.version } : d));
    }
    change('updating');
    if (device.id === 'node:linux' && device.state === 'ready') {
      setTimeout(() => change('failed'), 1800);
      return;
    }
    setTimeout(() => change('restarting'), 1800);
    setTimeout(() => change(device.id === 'node:laptop' && device.state === 'ready' ? 'unconfirmed' : 'updated'), 3900);
  }
  return <main style={{ maxWidth: 1160, margin: '24px auto', padding: 16 }}>
    <h2>Connection</h2>
    <div className={styles.flow}><div className={styles.map}>
      <NetworkMap graph={graph} selected={selected} preview={false} onSelect={item => select(item.id)}
        header="Device network" renderUpdate={item => <NodeUpdate name={item.title} target={target} busy={busy}
          device={devices.find(d => d.id === (item.local ? 'pc' : item.targetId))} start={start} />} />
    </div></div>
    {devices.some(d => d.state === 'failed') && <Alert mt="sm" color="red" title="Linux · Update failed">
      Package verification failed. The installed version is unchanged.</Alert>}
    {devices.some(d => d.state === 'unconfirmed') && <Alert mt="sm" color="yellow" title="Laptop · Unconfirmed">
      The device did not report the new version within 10 minutes.</Alert>}
  </main>;
}
createRoot(document.getElementById('root')!).render(
  <MantineProvider forceColorScheme="dark" theme={{ primaryColor: 'violet' }}><Preview /></MantineProvider>,
);
