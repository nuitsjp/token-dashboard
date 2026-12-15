import { useEffect, useRef, useState } from 'react';
import { Button, NativeSelect, TextInput } from '@mantine/core';
import { localHubId, remoteHubId, officeHubId, upstreamHubId, sampleHost } from './previewIdentity';
import { useConnection } from '../../features/analytics/queries';
import { SwitchButton } from '../../shared/SwitchButton';
import { HubCredentials, ServerFields } from './ConfigureHub';
import { ReplayFlow } from './ConnectionFlow';
import { NetworkMap } from './NetworkMap';
import { connectionGraph, type EditTarget } from './connectionGraph';
import { useSettingsDraft, type Draft } from './SettingsDraft';
import { Invite, Join, parseConnectionString, type Hub } from './ConnectionString';
import type { Participant } from './connectionGraph';
import flow from './ConnectionFlow.module.css';
import styles from './ConnectionCanvas.module.css';

function DisplaySource({ hubs, value, change }: {
  hubs: Hub[]; value: string; change: (id: string) => void;
}) {
  const [connecting, setConnecting] = useState(false);
  const [text, setText] = useState('');
  const info = parseConnectionString(text.trim(), hubs);
  return <div className={styles.display}>
    <NativeSelect label="Display" description="Show totals from" value={connecting ? 'connect' : value}
      data={[...hubs.map(hub => ({ value: hub.id, label: hub.name + (hub.id === 'pc' ? ' (This PC)' : '') })),
        { value: 'connect', label: 'Connect to another Hub…' }]}
      onChange={event => {
        const next = event.currentTarget.value;
        setConnecting(next === 'connect');
        setText('');
        if (next !== 'connect') change(next);
      }} />
    {connecting && <>
      <TextInput type="password" autoComplete="off" label="Connection string" placeholder="Paste a sample connection string"
        value={text} onChange={event => setText(event.currentTarget.value)}
        error={text && !info?.display ? 'Use a Display or Both string from a Hub in this diagram.' : undefined} />
      <Button disabled={!info?.display} onClick={() => {
        if (!info?.display) return;
        change(info.hub.id);
        setText('');
        setConnecting(false);
      }}>{info?.display ? 'Show totals from ' + info.hub.name : 'Connect'}</Button>
    </>}
  </div>;
}

const sections = { pc: 'This PC', read: 'Hub connection', send: 'Upload destination', relay: 'Hub' };

function Inspector({ draft, target, title, upload, setUpload, hubs, activeId, join, hubName, setHubName, display, setDisplay }: {
  hubName: string; setHubName: (name: string) => void;
  hubs: Hub[]; activeId: string; display: string; setDisplay: (id: string) => void;
  join: () => void; draft: Draft; target: keyof typeof sections; title: string;
  upload: string; setUpload: (id: string) => void;
}) {
  const { hubEnabled: host, collectorEnabled: collect } = draft;
  const hub = hubs.find(item => item.id === activeId);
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
            onClick={() => draft.setCollectorEnabled(!collect)} />
        </label>
        <label className={styles.toggle}>
          <span>Hub<small>Accept usage from other devices.</small></span>
          <SwitchButton role="switch" label="Hub" checked={host ? 'true' : 'false'} onClick={() => {
            if (host && display === 'pc') setDisplay('root');
            draft.setHubEnabled(!host);
          }} />
        </label>
        <div className={styles.upload}>
          <label className={styles.toggle}>
            <span>Usage upload<small>Send usage to another Hub.</small></span>
            <SwitchButton role="switch" label="Usage upload" checked={draft.upstreamEnabled ? 'true' : 'false'}
              onClick={() => draft.setUpstreamEnabled(!draft.upstreamEnabled)} />
          </label>
          {draft.upstreamEnabled && <NativeSelect aria-label="Upload destination" value={upload}
            data={[...hubs.filter(item => item.id !== 'pc' && item.id !== 'send')
              .map(item => ({ value: item.id, label: item.name })), { value: 'send', label: 'backup-01' }]}
            onChange={event => setUpload(event.currentTarget.value)} />}
        </div>
        <DisplaySource hubs={hubs.filter(item => item.id !== 'send')} value={display} change={setDisplay} />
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
  const [selected, select] = useState<Exclude<EditTarget, 'server'> | { relay: string }>('pc');
  const [upload, setUpload] = useState('root');
  const [display, setDisplay] = useState(draft.hubEnabled ? 'pc' : 'root');
  const [joining, setJoining] = useState(false);
  const [participants, setParticipants] = useState<Participant[]>([]);
  const [hubName, setHubName] = useState(() => localStorage.getItem('connection-preview.hubName') ?? '');
  useEffect(() => {
    localStorage.setItem('connection-preview.nodeName', draft.nodeName.trim());
    localStorage.setItem('connection-preview.hubName', hubName.trim());
  }, [draft.nodeName, hubName]);
  function edit(target: EditTarget | { relay: string }) {
    setJoining(false);
    select(target === 'server' ? 'pc' : target);
  }
  const { upstreamEnabled: send } = draft;
  const devices = data?.devices ?? [];
  const local = devices.find(device => device.nodeId === draft.saved.roles?.nodeId);
  const snapshot = data && {
    ...data, hubId: remoteHubId,
    devices: devices.filter(device => device !== local),
    sendOK: send ? true : null,
  };
  const graph = connectionGraph({ ...draft, nodeName: draft.nodeName.trim() || sampleHost, sameHub: upload !== 'send' },
    snapshot, false, participants);
  const pc = graph.nodes.find(node => node.local)!;
  for (const node of graph.nodes) {
    if (node.edit === 'read') node.title = 'ubuntu-01';
    if (node.edit === 'send') node.title = 'backup-01';
  }
  pc.edit = 'pc';
  pc.status = local?.status;
  // Keep the known upload tree in place when only the display subscription changes.
  if (draft.hubEnabled) pc.roles.Hub = draft.collectorEnabled ? local?.todayTokens ?? null : 0;
  const source = graph.nodes.find(node => node.id === display)!;
  pc.roles.Display = source.roles.Hub;
  graph.edges = graph.edges.filter(edge => edge.child !== pc);
  for (const parent of graph.nodes) {
    const sends = send && parent.id === upload;
    const reads = parent === source && parent !== pc;
    if (sends || reads) graph.edges.push({ child: pc, parent, upload: sends || undefined, stream: reads || undefined, offset: 0 });
  }
  for (const edge of graph.edges) {
    if (edge.parent === pc && edge.stream) edge.child.roles.Display = pc.roles.Hub;
  }
  if (draft.collectorEnabled) pc.roles.Collector = local?.todayTokens ?? null;
  const target = typeof selected === 'object' ? 'relay' : selected;
  const active = typeof selected === 'object' ? graph.nodes.find(node => node.id === selected.relay)!
    : selected === 'pc' ? pc : graph.nodes.find(node => node.edit === selected)!;
  const hubs = graph.nodes.filter(node => node.roles.Hub !== undefined).map(node => ({
    id: node.id, name: node.local ? hubName.trim() || node.title : node.title,
    uuid: node.local ? localHubId : node.edit === 'read' ? remoteHubId : node.edit === 'send' ? upstreamHubId : officeHubId,
    address: node.edit === 'read' ? draft.url : node.edit === 'send' ? draft.upstreamUrl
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
        upload={upload} setUpload={id => {
          setUpload(id);
          draft.setUseDisplayHub(id === 'root');
          draft.setUpstreamUrl(id === 'send' ? 'https://backup-01.example.invalid' : hubs.find(item => item.id === id)!.address);
        }}
        hubName={hubName} setHubName={setHubName}
        hubs={hubs} activeId={active.id} display={display} setDisplay={setDisplay} join={() => setJoining(true)} />}
    </div>
  </section>;
}
