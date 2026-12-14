import { useEffect, useRef, useState } from 'react';
import { Button, Checkbox, SegmentedControl, TextInput } from '@mantine/core';
import { localHubId, remoteHubId, officeHubId, upstreamHubId, sampleHost } from './previewIdentity';
import { useConnection } from '../../features/analytics/queries';
import { SwitchButton } from '../../shared/SwitchButton';
import { CollectLimitsField, HubCredentials, ServerFields } from './ConfigureHub';
import { ReplayFlow } from './ConnectionFlow';
import { NetworkMap } from './NetworkMap';
import { connectionGraph, type EditTarget } from './connectionGraph';
import { useSettingsDraft, type Draft } from './SettingsDraft';
import { Invite, Join, type Hub } from './ConnectionString';
import type { Participant } from './connectionGraph';
import flow from './ConnectionFlow.module.css';
import styles from './ConnectionCanvas.module.css';

function LocalSettings({ draft, edit }: { draft: Draft; edit: (target: EditTarget) => void }) {
  const { hubEnabled: host, collectorEnabled: collect } = draft;
  return <>
    <TextInput label="Node name" placeholder={sampleHost} value={draft.nodeName}
      onChange={event => draft.setNodeName(event.currentTarget.value)} />
    <label className={styles.toggle}>Local collector
      <SwitchButton role="switch" label="Local collector" checked={collect ? 'true' : 'false'}
        onClick={() => draft.setCollectorEnabled(!collect)} />
    </label>
    {collect && <CollectLimitsField draft={draft} />}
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

const sections = { pc: 'This PC', server: 'Built-in Hub', read: 'Hub connection', send: 'Upload destination', relay: 'Hub' };

function Inspector({ draft, target, title, edit, hub, join, hubName, setHubName }: {
  hubName: string; setHubName: (name: string) => void;
  hub?: Hub; join: () => void; draft: Draft; target: keyof typeof sections; title: string; edit: (target: EditTarget) => void;
}) {
  return <aside className={styles.inspector} aria-label={sections[target]}>
    <div className={styles.panelHeader}>
      <small>{sections[target]}</small><h3>{hub?.name ?? title}</h3>
    </div>
    <div className={styles.fields}>
      {hub && <Invite key={hub.address} hub={hub} join={join} />}
      {target === 'pc' ? <LocalSettings draft={draft} edit={edit} />
        : target !== 'relay' && <details className={styles.advanced}>
          <summary>Advanced settings</summary>
          {target === 'server' ? <>
            <TextInput label="Hub name" description="Leave blank to use the node name." value={hubName} placeholder={title}
              onChange={event => setHubName(event.currentTarget.value)} />
            <ServerFields draft={draft} />
          </> : <>
          <HubCredentials draft={draft} target={target} />
          {draft.source === 'Hub' && draft.upstreamEnabled && <Checkbox
            label="Use the same Hub for display and upload" checked={draft.shared}
            onChange={event => {
              draft.setUseDisplayHub(event.currentTarget.checked);
              edit(event.currentTarget.checked ? 'read' : 'send');
            }} />}
          </>}
        </details>}
    </div>
  </aside>;
}

// This entry uses the preview's cached snapshot. Edits stay in the settings draft.
export function ConnectionCanvas() {
  const draft = useSettingsDraft()!;
  const { data } = useConnection(draft.saved.generation, false);
  const map = useRef<HTMLDivElement>(null);
  const [selected, select] = useState<EditTarget | { relay: string }>('pc');
  const [joining, setJoining] = useState(false);
  const [participants, setParticipants] = useState<Participant[]>([]);
  const [hubName, setHubName] = useState(() => localStorage.getItem('connection-preview.hubName') ?? '');
  useEffect(() => {
    localStorage.setItem('connection-preview.nodeName', draft.nodeName.trim());
    localStorage.setItem('connection-preview.hubName', hubName.trim());
  }, [draft.nodeName, hubName]);
  function edit(target: EditTarget | { relay: string }) {
    setJoining(false);
    select(target);
  }
  const { upstreamEnabled: send, shared } = draft;
  const devices = data?.devices ?? [];
  const local = devices.find(device => device.nodeId === draft.saved.roles?.nodeId);
  const snapshot = data && {
    ...data, hubId: remoteHubId,
    devices: devices.filter(device => device !== local),
    sendOK: send ? true : null,
  };
  // Show the separate destination as soon as it is selected, before its URL is edited.
  const graph = connectionGraph({ ...draft, nodeName: draft.nodeName.trim() || sampleHost, sameHub: shared }, snapshot, false, {
    enabled: send,
    toggle: () => {
      if (selected === 'send') select('pc');
      draft.setUpstreamEnabled(!send);
    },
  }, participants);
  const pc = graph.nodes.find(node => node.local)!;
  for (const node of graph.nodes) {
    if (node.edit === 'read') node.title = 'ubuntu-01';
    if (node.edit === 'send') node.title = 'backup-01';
  }
  pc.status = local?.status;
  if (draft.collectorEnabled) pc.roles.Collector = local?.todayTokens ?? null;
  const target = typeof selected === 'string' ? selected : 'relay';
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
      }} /> : <Inspector key={active.id + target} draft={draft} target={target} edit={edit} title={active.title}
        hubName={hubName} setHubName={setHubName}
        hub={target === 'pc' ? undefined : hubs.find(hub => hub.id === active.id)} join={() => setJoining(true)} />}
    </div>
  </section>;
}
