import { useEffect, useRef, useState } from 'react';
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

const sections = { pc: 'This PC', server: 'Built-in Hub', read: 'Hub connection', send: 'Upload destination' };

function Inspector({ draft, target, title, edit, close }: {
  draft: Draft; target: EditTarget; title: string; edit: (target: EditTarget) => void; close: () => void;
}) {
  const panel = useRef<HTMLElement>(null);
  useEffect(() => {
    const el = panel.current!;
    (el.querySelector<HTMLInputElement>('input:not([type=checkbox])') ?? el).focus({ preventScroll: true });
  }, [target]);
  return <aside ref={panel} tabIndex={-1} className={styles.inspector} aria-label={sections[target]}>
    <div className={styles.panelHeader}>
      <div><small>{sections[target]}</small><h3>{title}</h3></div>
      <button type="button" aria-label="Close settings" onClick={close}>×</button>
    </div>
    <div className={styles.fields}>
      {target === 'pc' ? <LocalSettings draft={draft} edit={edit} />
        : target === 'server' ? <ServerFields draft={draft} />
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
    <div className={styles.panelFooter}>
      <span>Preview only</span>
      <Button size="xs" onClick={close}>Done</Button>
    </div>
  </aside>;
}

// This entry uses the preview's cached snapshot. Edits stay in the settings draft.
export function ConnectionCanvas() {
  const draft = useSettingsDraft()!;
  const { data } = useConnection(draft.saved.generation, false);
  const map = useRef<HTMLDivElement>(null);
  const [selected, select] = useState<EditTarget>();
  const origin = useRef<HTMLElement | null>(null);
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
      if (selected === 'send') close();
      draft.setUpstreamEnabled(!send);
    },
  });
  const pc = graph.nodes.find(node => node.local)!;
  pc.status = local?.status;
  if (draft.collectorEnabled) pc.roles.Collector = local?.todayTokens ?? null;
  const active = graph.nodes.find(node => selected === 'pc' ? node.local : node.edit === selected);
  function edit(target: EditTarget) {
    origin.current = document.activeElement as HTMLElement;
    select(target);
  }
  function close() {
    select(undefined);
    requestAnimationFrame(() => {
      const button = origin.current;
      if (button?.isConnected) button.focus({ preventScroll: true });
      else map.current?.querySelector<HTMLButtonElement>('[data-kind="pc"] button')?.focus({ preventScroll: true });
    });
  }
  const header = <>
    <h2>Connections</h2>
    <span className={styles.sample}>Sample data</span>
    <span className={styles.metric}>Today · Tokens</span>
    <ReplayFlow map={map} />
  </>;
  return <section className={flow.flow + ' ' + styles.canvas} aria-label="Connection settings"
    onKeyDown={event => { if (event.key === 'Escape' && selected) close(); }}>
    <div className={styles.layout}>
      <div ref={map} className={flow.map + ' ' + styles.map}>
        <NetworkMap graph={graph} onEdit={edit} selected={selected} header={header} preview={false} />
      </div>
      {selected && active && <Inspector draft={draft} target={selected} edit={select} close={close} title={active.title} />}
    </div>
  </section>;
}
