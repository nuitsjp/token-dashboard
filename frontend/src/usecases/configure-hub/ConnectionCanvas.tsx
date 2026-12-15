import { useEffect, useRef, useState } from 'react';
import { Button, NativeSelect, SegmentedControl, TextInput } from '@mantine/core';
import { localHubId, remoteHubId, officeHubId, sampleHost } from './previewIdentity';
import { useConnection } from '../../features/analytics/queries';
import { SwitchButton } from '../../shared/SwitchButton';
import { HubCredentials, ServerFields } from './ConfigureHub';
import { ReplayFlow } from './ConnectionFlow';
import { NetworkMap } from './NetworkMap';
import { cardHeight, connectionGraph, type EditTarget } from './connectionGraph';
import { useSettingsDraft, type Draft } from './SettingsDraft';
import { Invite, Join, parseConnectionString, type Hub } from './ConnectionString';
import type { Participant } from './connectionGraph';
import flow from './ConnectionFlow.module.css';
import styles from './ConnectionCanvas.module.css';

type Connection = {
  id: string;
  change: (id: string, canRead?: boolean) => void;
  display: boolean;
  setDisplay: (value: boolean) => void;
  source: 'collector' | 'local' | 'upstream' | undefined;
  chooseSource: boolean;
  setLocal: (value: boolean) => void;
};

function Upstream({ hubs, connection }: { hubs: Hub[]; connection: Connection }) {
  const [connecting, setConnecting] = useState(false);
  const [text, setText] = useState('');
  const info = parseConnectionString(text.trim(), hubs);
  return <>
    <NativeSelect label="Upstream Hub" value={connection.id}
      data={hubs.map(hub => ({ value: hub.id, label: hub.name }))}
      onChange={event => {
        connection.change(event.currentTarget.value);
        setConnecting(false);
        setText('');
      }} />
    {connecting ? <>
      <TextInput type="password" autoComplete="off" label="Connection string" placeholder="Paste a sample connection string"
        value={text} onChange={event => setText(event.currentTarget.value)}
        error={text && !info ? 'Use an upload string from another Hub in this diagram.' : undefined} />
      <div className={styles.actions}>
        <Button variant="subtle" onClick={() => { setConnecting(false); setText(''); }}>Cancel</Button>
        <Button disabled={!info} onClick={() => {
          if (!info) return;
          connection.change(info.hub.id, info.display);
          setText('');
          setConnecting(false);
        }}>{info ? 'Connect to ' + info.hub.name : 'Connect'}</Button>
      </div>
    </> : <Button size="compact-sm" variant="light" onClick={() => setConnecting(true)}>+ Connect to a Hub</Button>}
  </>;
}

function ConnectionRoles({ hubs, connection, draft }: { hubs: Hub[]; connection: Connection; draft: Draft }) {
  const { display, source, chooseSource } = connection;
  const canUpload = draft.collectorEnabled || draft.hubEnabled;
  const send = draft.upstreamEnabled;
  const name = hubs.find(hub => hub.id === connection.id)!.name;
  const description = source === 'local' ? 'This Hub' : source === 'collector' ? 'Local Collector' : name;
  return <>
    <div className={styles.connection}>
      <label className={styles.toggle}>
        <span>Usage upload<small>{canUpload ? 'Send usage to an upstream Hub.' : 'Enable Collector or Hub first.'}</small></span>
        <SwitchButton role="switch" label="Usage upload" checked={send ? 'true' : 'false'}
          disabled={!canUpload} onClick={() => draft.setUpstreamEnabled(!send)} />
      </label>
      {send && <Upstream hubs={hubs} connection={connection} />}
    </div>
    <div className={styles.connection}>
      <label className={styles.toggle}>
        <span>Display<small>{source ? (display ? 'Showing usage from ' : 'Show usage from ') + description + '.'
          : send ? 'This connection only allows uploads.' : 'Enable Collector or Hub first.'}</small></span>
        <SwitchButton role="switch" label="Display" checked={display ? 'true' : 'false'}
          disabled={!source} onClick={() => connection.setDisplay(!display)} />
      </label>
      {display && chooseSource && <div>
        <span className={styles.sourceLabel}>Display source</span>
        <SegmentedControl fullWidth aria-label="Display source" value={source}
          data={[{ value: 'local', label: 'This Hub' }, { value: 'upstream', label: 'Upstream Hub' }]}
          onChange={value => connection.setLocal(value === 'local')} />
      </div>}
    </div>
  </>;
}

const sections = { pc: 'This PC', read: 'Hub connection', relay: 'Hub' };

function Inspector({ draft, target, title, connection, hubs, activeId, join, hubName, setHubName }: {
  hubName: string; setHubName: (name: string) => void;
  hubs: Hub[]; activeId: string; connection: Connection;
  join: () => void; draft: Draft; target: keyof typeof sections; title: string;
}) {
  const { hubEnabled: host, collectorEnabled: collect } = draft;
  const hub = hubs.find(item => item.id === activeId);
  function changeRoles(collector: boolean, hubEnabled: boolean) {
    draft.setCollectorEnabled(collector);
    draft.setHubEnabled(hubEnabled);
    if (!collector && !hubEnabled) {
      draft.setUpstreamEnabled(false);
      connection.setDisplay(false);
    }
  }
  return <aside className={styles.inspector} aria-label={sections[target]}>
    <div className={styles.panelHeader}>
      <small>{sections[target]}</small><h3>{title}</h3>
    </div>
    <div className={styles.fields}>
      {target === 'pc' && <>
        <TextInput label="Node name" placeholder={sampleHost} value={draft.nodeName}
          onChange={event => draft.setNodeName(event.currentTarget.value)} />
        <label className={styles.toggle}>
          <span>Collector<small>Collect usage on this PC.</small></span>
          <SwitchButton role="switch" label="Collector" checked={collect ? 'true' : 'false'}
            onClick={() => changeRoles(!collect, host)} />
        </label>
        <label className={styles.toggle}>
          <span>Hub<small>Accept usage from other devices.</small></span>
          <SwitchButton role="switch" label="Hub" checked={host ? 'true' : 'false'}
            onClick={() => changeRoles(collect, !host)} />
        </label>
        <ConnectionRoles hubs={hubs.filter(item => item.id !== 'pc')} connection={connection} draft={draft} />
      </>}
      {hub && <Invite key={hub.address} hub={hub} join={join} />}
      {hub && target !== 'relay' && <details className={styles.advanced}>
        <summary>Advanced settings</summary>
        {target === 'pc' ? <>
          <TextInput label="Hub name" description="Leave blank to use the node name." value={hubName} placeholder={title}
            onChange={event => setHubName(event.currentTarget.value)} />
          <ServerFields draft={draft} />
        </> : <HubCredentials draft={draft} target={target} />}
      </details>}
    </div>
  </aside>;
}

// This entry uses the preview's cached snapshot. Edits stay in the settings draft.
export function ConnectionCanvas() {
  const draft = useSettingsDraft()!;
  const { data } = useConnection(draft.saved.generation, false);
  const map = useRef<HTMLDivElement>(null);
  const [selected, select] = useState<'pc' | 'read' | { relay: string }>('pc');
  const [connected, setConnected] = useState('root');
  const [displayEnabled, setDisplayEnabled] = useState(true);
  const [preferLocal, setPreferLocal] = useState(draft.hubEnabled);
  const [readAccess, setReadAccess] = useState<Record<string, boolean>>({});
  const [joining, setJoining] = useState(false);
  const [participants, setParticipants] = useState<Participant[]>([]);
  const [hubName, setHubName] = useState(() => localStorage.getItem('connection-preview.hubName') ?? '');
  useEffect(() => {
    localStorage.setItem('connection-preview.nodeName', draft.nodeName.trim());
    localStorage.setItem('connection-preview.hubName', hubName.trim());
  }, [draft.nodeName, hubName]);
  function edit(target: EditTarget | { relay: string }) {
    setJoining(false);
    select(typeof target === 'object' || target === 'read' ? target : 'pc');
  }
  const { upstreamEnabled: send, hubEnabled: host, collectorEnabled: collect } = draft;
  const canRead = send && readAccess[connected] !== false;
  const source = host && (preferLocal || !canRead) ? 'local' : canRead ? 'upstream'
    : !send && collect ? 'collector' : undefined;
  const display = displayEnabled && !!source;
  const stream = display && source === 'upstream';
  const devices = data?.devices ?? [];
  const local = devices.find(device => device.nodeId === draft.saved.roles?.nodeId);
  const snapshot = data && {
    ...data, hubId: remoteHubId,
    devices: devices.filter(device => device !== local),
    sendOK: send ? true : null,
  };
  const graph = connectionGraph({ ...draft, nodeName: draft.nodeName.trim() || sampleHost },
    snapshot, false, participants);
  const pc = graph.nodes.find(node => node.local)!;
  for (const node of graph.nodes) {
    if (node.edit === 'read') node.title = 'ubuntu-01';
  }
  pc.edit = 'pc';
  pc.status = local?.status;
  const parent = graph.nodes.find(node => node.id === connected)!;
  if (draft.hubEnabled) pc.roles.Hub = draft.collectorEnabled ? local?.todayTokens ?? null : 0;
  const height = cardHeight(pc);
  if (collect) pc.roles.Collector = local?.todayTokens ?? null;
  if (display) pc.roles.Display = stream ? parent.roles.Hub : host ? pc.roles.Hub : pc.roles.Collector;
  else delete pc.roles.Display;
  pc.y += (height - cardHeight(pc)) / 2;
  graph.edges = graph.edges.filter(edge => edge.child !== pc);
  if (send) graph.edges.push({ child: pc, parent, upload: true, stream: stream || undefined, offset: 0 });
  for (const edge of graph.edges) {
    if (edge.parent === pc && edge.stream) edge.child.roles.Display = pc.roles.Hub;
  }
  const target = typeof selected === 'object' ? 'relay' : selected;
  const active = typeof selected === 'object' ? graph.nodes.find(node => node.id === selected.relay)!
    : selected === 'pc' ? pc : graph.nodes.find(node => node.edit === selected)!;
  const hubs = graph.nodes.filter(node => node.roles.Hub !== undefined).map(node => ({
    id: node.id, name: node.local ? hubName.trim() || node.title : node.title,
    uuid: node.local ? localHubId : node.edit === 'read' ? remoteHubId : officeHubId,
    address: node.edit === 'read' ? draft.url
      : node.local ? 'https://studio-hub.example.invalid' : 'https://' + node.title + '.example.invalid',
  }));
  const header = <>
    <h2>Connections</h2>
    <span className={styles.sample}>Sample data</span>
    <Button size="compact-sm" variant="light" onClick={() => setJoining(true)}>+ New device</Button>
    <ReplayFlow map={map} />
  </>;
  return <section className={flow.flow + ' ' + styles.canvas} aria-label="Connection settings">
    <div className={styles.layout}>
      <div ref={map} className={flow.map + ' ' + styles.map}>
        <NetworkMap key={participants.length} graph={graph} onEdit={edit} selected={joining ? undefined : active.id}
          onHub={relay => edit({ relay })} header={header} preview={false} />
      </div>
      {joining ? <Join hubs={hubs} name={'Device ' + (participants.length + 1)} connect={device => {
        setParticipants([...participants, device]);
        const hub = graph.nodes.find(node => node.id === device.hub)!;
        edit(hub.edit ?? { relay: hub.id });
      }} /> : <Inspector key={active.id + target} draft={draft} target={target} title={active.title}
        connection={{
          id: connected, display, source, chooseSource: host && canRead, setLocal: setPreferLocal,
          setDisplay: setDisplayEnabled,
          change: (id, granted) => {
            setConnected(id);
            if (granted !== undefined) setReadAccess({ ...readAccess, [id]: granted });
          },
        }}
        hubName={hubName} setHubName={setHubName}
        hubs={hubs} activeId={active.id} join={() => setJoining(true)} />}
    </div>
  </section>;
}
