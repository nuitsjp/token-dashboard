import { useRef, useState } from 'react';
import { Button, Checkbox, SegmentedControl } from '@mantine/core';
import { useConnection } from '../../features/analytics/queries';
import { SwitchButton } from '../../shared/SwitchButton';
import { CollectorFields, HubCredentials, ServerFields } from './ConfigureHub';
import { ReplayFlow } from './ConnectionFlow';
import { NetworkMap } from './NetworkMap';
import { connectionGraph, type EditTarget } from './connectionGraph';
import { useSettingsDraft, type Draft } from './SettingsDraft';
import flow from './ConnectionFlow.module.css';
import styles from './ConnectionCanvas.module.css';

function LocalSettings({ draft, edit }: { draft: Draft; edit: (target: EditTarget) => void }) {
  const { hubEnabled: host, collectorEnabled: collect } = draft;
  return <>
    <label className={styles.toggle}>Local collector
      <SwitchButton role="switch" label="Local collector" checked={collect ? 'true' : 'false'}
        onClick={() => draft.setCollectorEnabled(!collect)} />
    </label>
    {collect && <CollectorFields draft={draft} />}
    <label className={styles.toggle}>Built-in Hub
      <SwitchButton role="switch" label="Built-in Hub" checked={host ? 'true' : 'false'} onClick={() => {
        if (host && draft.source === 'Local') draft.setSource('Hub');
        draft.setHubEnabled(!host);
      }} />
    </label>
    {host && <>
      <Button variant="light" onClick={() => edit('server')}>Built-in Hub settings</Button>
      <span>Display source</span>
      <SegmentedControl value={draft.source} onChange={draft.setSource}
        data={[{ value: 'Local', label: 'Built-in Hub' }, { value: 'Hub', label: 'Remote Hub' }]} />
    </>}
  </>;
}

function DeviceTokens() {
  const [kind, setKind] = useState('Send');
  const [token, setToken] = useState('');
  const [status, setStatus] = useState('');
  async function copy() {
    try {
      await navigator.clipboard.writeText(token);
      setStatus('Copied');
    } catch {
      setStatus('Clipboard unavailable. Select the token and copy it manually.');
    }
  }
  return <div className={styles.tokens}>
    <h4>New device token</h4>
    <SegmentedControl fullWidth data={['Send', 'Read']} value={kind} onChange={value => {
      setKind(value);
      setToken('');
      setStatus('');
    }} />
    <small>{kind === 'Send' ? 'Upload usage to this Hub.' : 'View totals from this Hub.'} Sample only.</small>
    <Button size="sm" onClick={() => {
      setToken('demo-' + kind.toLowerCase() + '-' + crypto.randomUUID());
      setStatus('');
    }}>Issue token</Button>
    {token && <div className={styles.copy}>
      <input aria-label="Issued sample token" readOnly value={token} onFocus={event => event.currentTarget.select()} />
      <Button size="xs" variant="light" onClick={copy}>Copy</Button>
    </div>}
    {status && <small role="status">{status}</small>}
  </div>;
}

const sections = { pc: 'This PC', server: 'Built-in Hub', read: 'Hub connection', send: 'Upload destination', relay: 'Hub' };

function Inspector({ draft, target, title, edit }: {
  draft: Draft; target: keyof typeof sections; title: string; edit: (target: EditTarget) => void;
}) {
  return <aside className={styles.inspector} aria-label={sections[target]}>
    <div className={styles.panelHeader}>
      <small>{sections[target]}</small><h3>{title}</h3>
    </div>
    <div className={styles.fields}>
      {target !== 'pc' && <DeviceTokens />}
      {target === 'pc' ? <LocalSettings draft={draft} edit={edit} />
        : target === 'server' ? <ServerFields draft={draft} />
        : target === 'relay' ? null
        : <>
          <HubCredentials draft={draft} target={target} />
          {draft.source === 'Hub' && draft.upstreamEnabled && <Checkbox
            label="Use the same Hub for display and upload" checked={draft.shared}
            onChange={event => {
              draft.setUseDisplayHub(event.currentTarget.checked);
              edit(event.currentTarget.checked ? 'read' : 'send');
            }} />}
        </>}
    </div>
  </aside>;
}

// This entry uses the preview's cached snapshot. Edits stay in the settings draft.
export function ConnectionCanvas() {
  const draft = useSettingsDraft()!;
  const { data } = useConnection(draft.saved.generation, false);
  const map = useRef<HTMLDivElement>(null);
  const [selected, select] = useState<EditTarget | { relay: string }>('pc');
  const { upstreamEnabled: send, shared, source } = draft;
  const remote = source === 'Hub';
  const devices = data?.devices ?? [];
  const local = devices.find(device => device.nodeId === draft.saved.roles?.nodeId);
  const snapshot = data && {
    ...data, hubId: remote && data.source === 'Hub' ? data.hubId : '',
    devices: devices.filter(device => device !== local),
    sendOK: send ? true : null,
  };
  // Show the separate destination as soon as it is selected, before its URL is edited.
  const graph = connectionGraph({ ...draft, sameHub: shared }, snapshot, false, {
    enabled: send,
    toggle: () => {
      if (selected === 'send') select('pc');
      draft.setUpstreamEnabled(!send);
    },
  });
  const pc = graph.nodes.find(node => node.local)!;
  pc.status = local?.status;
  if (draft.collectorEnabled) pc.roles.Collector = local?.todayTokens ?? null;
  const target = typeof selected === 'string' ? selected : 'relay';
  const active = typeof selected === 'object' ? graph.nodes.find(node => node.id === selected.relay)!
    : selected === 'pc' ? pc : graph.nodes.find(node => node.edit === selected)!;
  const header = <>
    <h2>Connections</h2>
    <span className={styles.sample}>Sample data</span>
    <span className={styles.metric}>Today · Tokens</span>
    <ReplayFlow map={map} />
  </>;
  return <section className={flow.flow + ' ' + styles.canvas} aria-label="Connection settings">
    <div className={styles.layout}>
      <div ref={map} className={flow.map + ' ' + styles.map}>
        <NetworkMap graph={graph} onEdit={select} selected={active.id}
          onHub={relay => select({ relay })} header={header} preview={false} />
      </div>
      <Inspector key={active.id + target} draft={draft} target={target} edit={select} title={active.title} />
    </div>
  </section>;
}
