import { useEffect, useRef, useState } from 'react';
import { Badge, Button, Group, SegmentedControl, Text, TextInput } from '@mantine/core';
import { copyConnectionString } from '../../features/settings/queries';
import { useConnection } from '../../features/analytics/queries';
import { SwitchButton } from '../../shared/SwitchButton';
import { ErrorNotice } from '../../shared/ErrorNotice';
import { publicError } from '../../shared/errors';
import { ConnectionStatus, ReplayFlow } from './ConnectionFlow';
import { NetworkMap } from './NetworkMap';
import { connectionGraph, type EditTarget } from './connectionGraph';
import { useSettingsDraft, type Draft } from './SettingsDraft';
import { parseConnectionString } from './ConnectionString';
import flow from './ConnectionFlow.module.css';
import styles from './ConnectionCanvas.module.css';

function TokenField({ label, isSet, value, error, onChange }: {
  label: string; isSet?: boolean; value: string; error?: string; onChange: (value: string) => void;
}) {
  return <TextInput type="password" autoComplete="off" aria-label={label} value={value} error={error}
    label={<Group gap="xs" component="span">
      {label}
      <Badge size="sm" variant="light" color={isSet ? 'green' : 'gray'}>{isSet ? 'Set' : 'Not set'}</Badge>
    </Group>}
    placeholder={isSet ? 'Blank keeps saved token' : 'Enter token'}
    onChange={event => onChange(event.currentTarget.value)} />;
}

function Invite({ draft, local = false }: { draft: Draft; local?: boolean }) {
  const { saved, connectionDirty } = draft;
  const roles = saved.roles;
  const address = local ? roles?.hubAddress : roles?.upstreamUrl;
  const canRead = local ? roles?.hubReadTokenSet : saved.tokenSet && address === saved.url;
  const [display, setDisplay] = useState(true);
  const [result, setResult] = useState('');
  const [copying, setCopying] = useState(false);
  const hint = connectionDirty ? 'Save changes before inviting a device.'
    : !local && !roles?.upstreamTokenSet ? 'A saved send token is required to invite a device.'
    : !address ? 'Use a listen address reachable from another device.' : '';
  async function copy() {
    if (!address) return;
    setCopying(true);
    try {
      await copyConnectionString(local, address, !!canRead && display);
      setResult('Copied. Paste on the new device.');
    } catch (error) {
      setResult(publicError(error).message);
    } finally {
      setCopying(false);
    }
  }
  return <div className={styles.connection}>
    <b>Invite another device</b>
    {hint ? <small>{hint}</small> : <>
      <small className={styles.destination}>{address}</small>
      {canRead ? <SegmentedControl fullWidth size="xs" aria-label="Device access" disabled={copying}
        data={['Upload only', 'Upload & display']} value={display ? 'Upload & display' : 'Upload only'}
        onChange={value => { setDisplay(value === 'Upload & display'); setResult(''); }} />
        : <small>Upload only</small>}
      <small>Includes saved tokens. Share only with trusted devices.</small>
      <Button loading={copying} onClick={copy}>Copy connection string</Button>
      {result && <small role="status">{result}</small>}
    </>}
  </div>;
}

function Credentials({ draft }: { draft: Draft }) {
  const { fields, saved } = draft;
  return <>
    <TextInput label="Hub URL" placeholder="https://hub.example.com" value={draft.upstreamUrl}
      error={fields.url || fields['roles.upstreamUrl']} onChange={event => draft.setUpstreamUrl(event.currentTarget.value)} />
    {draft.upstreamEnabled && <TokenField label="Send token"
      isSet={saved.roles?.upstreamTokenSet && !draft.destinationChanged} value={draft.upstreamToken}
      error={fields['roles.upstreamToken']} onChange={draft.setUpstreamToken} />}
    <TokenField label="Read token" isSet={saved.tokenSet && draft.upstreamUrl === saved.url}
      value={draft.token} error={fields.token} onChange={draft.setToken} />
  </>;
}

function Upstream({ draft, name }: { draft: Draft; name: string }) {
  const [connecting, setConnecting] = useState(false);
  const [text, setText] = useState('');
  const info = parseConnectionString(text.trim());
  const configured = !!draft.saved.roles?.upstreamTokenSet;
  const fields = draft.fields;
  const error = fields.url || fields.token || fields['roles.upstreamUrl'] || fields['roles.upstreamToken'];
  function close() {
    setConnecting(false);
    setText('');
  }
  return <>
    {draft.upstreamUrl && <div className={styles.destination}>
      <span className={styles.sourceLabel}>Upstream Hub</span><b>{name}</b>
    </div>}
    {connecting ? <>
      <TextInput type="password" autoComplete="off" label="Connection string" placeholder="Paste a connection string"
        value={text} onChange={event => setText(event.currentTarget.value)}
        error={text && !info ? 'Enter a valid Hub connection string.' : undefined} />
      {info && <div className={styles.review}>
        <b>{info.address}</b><span>{info.read ? 'Upload & display' : 'Upload only'}</span>
      </div>}
      <div className={styles.actions}>
        <Button variant="subtle" onClick={close}>Cancel</Button>
        <Button disabled={!info} onClick={() => {
          if (!info) return;
          draft.connectHub(info);
          close();
        }}>Connect</Button>
      </div>
    </> : <Button size="compact-sm" variant="light" onClick={() => setConnecting(true)}>+ Connect to a Hub</Button>}
    {configured ? <details className={styles.advanced} open={!!error}>
      <summary>Connection details</summary>
      <Credentials draft={draft} />
    </details> : !connecting && <Credentials draft={draft} />}
  </>;
}

function UpdateSettings({ draft }: { draft: Draft }) {
  const { fields, saved } = draft;
  const parent = draft.upstreamEnabled || draft.source === 'Hub';
  if (!parent && !draft.hubEnabled) return null;
  return <details className={styles.advanced} open={!!(fields['roles.hubUpdateToken'] || fields['roles.upstreamUpdateToken'])}>
    <summary>Remote updates</summary>
    <label className={styles.toggle}>
      <span>Allow remote updates<small>Allow a Hub administrator to update and restart this app.</small></span>
      <SwitchButton role="switch" label="Allow remote updates" checked={draft.allowRemoteUpdate ? 'true' : 'false'}
        onClick={() => draft.setAllowRemoteUpdate(!draft.allowRemoteUpdate)} />
    </label>
    {parent && <div>
      <Text size="xs" c="dimmed" mb="xs">To manage all devices from this PC, enter the update token from your Hub. Use HTTPS or loopback.</Text>
      {!draft.clearUpstreamUpdateToken && <TokenField label="Upstream update token"
        isSet={saved.roles?.upstreamUpdateTokenSet && !draft.destinationChanged}
        value={draft.upstreamUpdateToken} error={fields['roles.upstreamUpdateToken']} onChange={draft.setUpstreamUpdateToken} />}
      {saved.roles?.upstreamUpdateTokenSet && !draft.destinationChanged &&
        <Button size="compact-xs" variant="subtle" onClick={() => {
          draft.setUpstreamUpdateToken(''); draft.setClearUpstreamUpdateToken(!draft.clearUpstreamUpdateToken);
        }}>{draft.clearUpstreamUpdateToken ? 'Undo removal' : 'Remove upstream update token'}</Button>}
    </div>}
    {draft.hubEnabled && <div>
      <Text size="xs" c="dimmed" mb="xs">Set a separate token for devices allowed to start network updates through this Hub.</Text>
      {!draft.clearHubUpdateToken && <TokenField label="Hub update token" isSet={saved.roles?.hubUpdateTokenSet}
        value={draft.hubUpdateToken} error={fields['roles.hubUpdateToken']} onChange={draft.setHubUpdateToken} />}
      {saved.roles?.hubUpdateTokenSet &&
        <Button size="compact-xs" variant="subtle" onClick={() => {
          draft.setHubUpdateToken(''); draft.setClearHubUpdateToken(!draft.clearHubUpdateToken);
        }}>{draft.clearHubUpdateToken ? 'Undo removal' : 'Remove Hub update token'}</Button>}
    </div>}
  </details>;
}

function LocalSettings({ draft, title, upstream }: { draft: Draft; title: string; upstream: string }) {
  const { hubEnabled: host, collectorEnabled: collect, upstreamEnabled: send, displayEnabled: display,
    canReadUpstream: canRead, fields, saved } = draft;
  const remote = draft.source === 'Hub';
  const canDisplay = remote || host || (send ? canRead : collect);
  const description = remote || (!host && send) ? upstream : host ? 'This Hub' : 'Local Collector';
  const hubError = Object.keys(fields).some(key => key.startsWith('roles.hub'));
  return <>
    <TextInput label="Node name" placeholder="This PC" value={draft.nodeName} error={fields['roles.nodeName']}
      onChange={event => draft.setNodeName(event.currentTarget.value)} />
    <label className={styles.toggle}>
      <span>Collector<small>Collect usage on this PC.</small></span>
      <SwitchButton role="switch" label="Collector" checked={collect ? 'true' : 'false'}
        onClick={() => draft.setCollectorEnabled(!collect)} />
    </label>
    <label className={styles.toggle}>
      <span>Hub<small>Accept usage from other devices.</small></span>
      <SwitchButton role="switch" label="Hub" checked={host ? 'true' : 'false'}
        onClick={() => draft.setHubEnabled(!host)} />
    </label>
    <div className={styles.connection}>
      <label className={styles.toggle}>
        <span>Usage upload<small>{collect || host ? 'Send usage to an upstream Hub.' : 'Enable Collector or Hub first.'}</small></span>
        <SwitchButton role="switch" label="Usage upload" checked={send ? 'true' : 'false'}
          disabled={!collect && !host} onClick={() => draft.setUpstreamEnabled(!send)} />
      </label>
      {send && <Upstream draft={draft} name={upstream} />}
    </div>
    <div className={styles.connection}>
      <label className={styles.toggle}>
        <span>Display<small>{canDisplay ? (display ? 'Showing usage from ' : 'Show usage from ') + description + '.'
          : send ? 'Add a read token to view Hub totals.' : 'Enable Collector or Hub first.'}</small></span>
        <SwitchButton role="switch" label="Display" checked={display ? 'true' : 'false'}
          disabled={!canDisplay} onClick={() => draft.setDisplayEnabled(!display)} />
      </label>
      {display && host && send && canRead && <div>
        <span className={styles.sourceLabel}>Display source</span>
        <SegmentedControl fullWidth aria-label="Display source" value={draft.source}
          data={[{ value: 'Local', label: 'This Hub' }, { value: 'Hub', label: 'Upstream Hub' }]}
          onChange={value => draft.setSource(value === 'Local' ? 'Local' : 'Hub')} />
      </div>}
    </div>
    <UpdateSettings draft={draft} />
    {host && <Invite key={String(draft.connectionDirty)} draft={draft} local />}
    {host && <details className={styles.advanced} open={hubError}>
      <summary>Advanced settings</summary>
      <TextInput label="Hub name" description="Leave blank to use the node name." value={draft.hubName}
        placeholder={title} error={fields['roles.hubName']} onChange={event => draft.setHubName(event.currentTarget.value)} />
      <TextInput label="Listen address" placeholder="127.0.0.1:17321" value={draft.hubListen} error={fields['roles.hubListen']}
        onChange={event => draft.setHubListen(event.currentTarget.value)} />
      <TokenField label="Hub ingest token" isSet={saved.roles?.hubIngestTokenSet}
        value={draft.hubIngestToken} error={fields['roles.hubIngestToken']} onChange={draft.setHubIngestToken} />
      <TokenField label="Hub read token" isSet={saved.roles?.hubReadTokenSet}
        value={draft.hubReadToken} error={fields['roles.hubReadToken']} onChange={draft.setHubReadToken} />
    </details>}
  </>;
}

function Canvas({ draft }: { draft: Draft }) {
  const query = useConnection(draft.saved.generation, true);
  const data = !query.isError && query.data?.source === draft.saved.source ? query.data : undefined;
  const map = useRef<HTMLDivElement>(null);
  const [selected, select] = useState<EditTarget>('pc');
  const graph = connectionGraph(draft, data);
  const pc = graph.nodes.find(node => node.local)!;
  const upstream = graph.nodes.find(node => node.edit === 'read');
  const active = selected === 'read' && upstream ? upstream : pc;
  const error = draft.errorFor('connection');
  useEffect(() => {
    if (error && Object.keys(draft.fields).some(key => /^roles\.(node|hub)/.test(key))) select('pc');
  }, [error, draft.fields]);
  const header = <>
    <h2>Connection settings</h2>
    <span>{draft.connectionDirty ? 'Preview' : data?.readOK === false && data.todayTokens != null
      ? 'Today · Last known usage' : 'Today · Tokens'}</span>
    <span className={flow.hint}>Scroll to zoom · Drag to pan</span>
    <ReplayFlow map={map} />
  </>;
  return <section className={flow.flow + ' ' + styles.canvas} aria-label="Connection settings">
    <div className={styles.layout}>
      <div className={styles.diagram}>
        <div ref={map} className={flow.map + ' ' + styles.map}>
          <NetworkMap key={draft.saved.source} graph={graph} onEdit={select} selected={active.id}
            header={header} preview={draft.connectionDirty} />
        </div>
        <ConnectionStatus draft={draft} data={data} failed={query.isError} />
      </div>
      <aside className={styles.inspector} aria-label={active.local ? 'This PC' : 'Hub connection'}>
        <div className={styles.panelHeader}>
          <small>{active.local ? 'This PC' : 'Hub connection'}</small><h3>{active.title}</h3>
        </div>
        <fieldset disabled={draft.saving}>
          <div key={active.id} className={styles.fields}>
            {active.local ? <LocalSettings draft={draft} title={pc.title} upstream={graph.upstreamName} />
              : <>
                {!draft.connectionDirty && draft.displayOffHint && !draft.hubEnabled && <Text size="sm">
                  Display is off on this PC. The map only shows the upload route. {draft.displayOffHint}
                </Text>}
                <Invite key={String(draft.connectionDirty)} draft={draft} />
                <details className={styles.advanced} open={!!error}>
                  <summary>Connection details</summary>
                  <Credentials draft={draft} />
                </details>
                <Button variant="light" onClick={() => select('pc')}>Back to this PC</Button></>}
          </div>
        </fieldset>
        <div className={styles.save}>
          <ErrorNotice error={error} />
          <Group justify="space-between" gap="xs">
            <span role="status">{draft.connectionDirty ? 'Unsaved changes' : draft.done && 'Saved.'}</span>
            <Button loading={draft.saving} onClick={draft.submitConnection}>Save</Button>
          </Group>
        </div>
      </aside>
    </div>
  </section>;
}

export function ConnectionCanvas() {
  const draft = useSettingsDraft();
  return draft && <Canvas draft={draft} />;
}
