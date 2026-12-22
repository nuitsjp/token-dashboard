import { useEffect, useMemo, useRef, useState } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { Alert, Badge, Button, Checkbox, Group, NativeSelect, SegmentedControl, Text, TextInput } from '@mantine/core';
import type { RemoteConfigStatus, RemoteConfigView } from '@bindings/token-monitor-turzx/internal/fleet/models';
import { copyConnectionString, getHubAccess, testConnection } from '../../features/settings/queries';
import type { Connection } from '@bindings/token-monitor-turzx/internal/usage/models';
import { appInfo } from '../../features/application/queries';
import { useConnection } from '../../features/analytics/queries';
import { useRemoteConfig, useRemoteConfigStatus, useSaveRemoteConfig } from '../../features/remote-config/queries';
import { SwitchButton } from '../../shared/SwitchButton';
import { ErrorNotice } from '../../shared/ErrorNotice';
import { publicError } from '../../shared/errors';
import { ConnectionStatus, ReplayFlow } from './ConnectionFlow';
import { useDeviceUpdate } from '../../features/updates/queries';
import { useExit } from '../../shared/ExitContext';
import { NodeUpdate, nodeVersion } from './NodeUpdate';
import { NetworkMap } from './NetworkMap';
import { connectionGraph, type GraphNode, type RemotePreview } from './connectionGraph';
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

function useHubAccess(enabled: boolean) {
  return useQuery({ queryKey: ['hub-access'], queryFn: () => getHubAccess(false), enabled, staleTime: 5000 });
}

function addressOption(item: { address: string; adapter: string }) {
  return { label: item.adapter + ' · ' + new URL(item.address).hostname, value: item.address };
}

function Invite({ draft, local = false }: { draft: Draft; local?: boolean }) {
  const { saved, connectionDirty } = draft;
  const roles = saved.roles;
  const [selected, setSelected] = useState('');
  const access = useHubAccess(local && !!roles?.hubEnabled);
  const choices = access.data?.addresses ?? [];
  const address = local ? choices.find(item => item.address === selected)?.address ?? choices[0]?.address : roles?.upstreamUrl;
  const canRead = local ? roles?.hubReadTokenSet : saved.tokenSet && address === saved.url;
  const [display, setDisplay] = useState(true);
  const [result, setResult] = useState('');
  const [copying, setCopying] = useState(false);
  const hint = connectionDirty ? 'Save changes before inviting a device.'
    : !local && !roles?.upstreamTokenSet ? 'A saved send token is required to invite a device.'
    : local && access.isLoading ? 'Checking addresses…' : !address ? 'Use a listen address reachable from another device.' : '';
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
      {local && <NativeSelect label="Connection address" disabled={copying} value={address}
        onChange={event => { setSelected(event.currentTarget.value); setResult(''); }}
        data={[...choices.filter(item => !item.virtual).map(addressOption),
          ...(choices.some(item => item.virtual) ? [{ group: 'Other network addresses', items: choices.filter(item => item.virtual).map(addressOption) }] : [])]} />}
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

function ConnectionTest({ info }: { info: NonNullable<ReturnType<typeof parseConnectionString>> }) {
  const test = useMutation({ mutationFn: () => testConnection(info.address, info.send, info.read ?? '') });
  return <>
    <Button variant="light" loading={test.isPending} onClick={() => test.mutate()}>Test connection</Button>
    {(test.data || test.isError) && <Text size="sm" role="status" c={test.data === 'Connected' ? 'teal.3' : 'orange.3'}>
      {test.data ?? 'Connection failed'}
    </Text>}
  </>;
}

function Upstream({ draft, name }: { draft: Draft; name: string }) {
  const [connecting, setConnecting] = useState(false);
  const [text, setText] = useState('');
  const [revision, setRevision] = useState(0);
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
        value={text} onChange={event => { setText(event.currentTarget.value); setRevision(value => value + 1); }}
        error={text && !info ? 'Enter a valid Hub connection string.' : undefined} />
      {info && <div className={styles.review}>
        <b>{info.address}</b><span>{info.read ? 'Upload & display' : 'Upload only'}</span>
      </div>}
      {info && <ConnectionTest key={revision} info={info} />}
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
    <label className={styles.toggle}>
      <span>Allow remote configuration<small>Allow a Hub administrator to edit this device&apos;s name and roles remotely.</small></span>
      <SwitchButton role="switch" label="Allow remote configuration" checked={draft.allowRemoteConfig ? 'true' : 'false'}
        onClick={() => draft.setAllowRemoteConfig(!draft.allowRemoteConfig)} />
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
  const access = useHubAccess(host && !!saved.roles?.hubEnabled);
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
    {host && <div className={styles.connection}>
      <TextInput label="Listen address" placeholder="0.0.0.0:17321" value={draft.hubListen} error={fields['roles.hubListen']}
        onChange={event => draft.setHubListen(event.currentTarget.value)} />
      <b>Windows Firewall</b>
      <Group gap="sm">
        {([['Private', 2], ['Domain', 1], ['Public', 4]] as const).map(([name, mask]) =>
          <Checkbox key={name} size="xs" label={name} checked={!!(draft.profiles & mask)}
            onChange={() => draft.setProfiles(draft.profiles ^ mask)} />)}
      </Group>
      <small>Allow inbound TCP on the selected networks. Changes may require administrator approval.</small>
      {saved.roles?.hubEnabled && <small role="status">Firewall · {draft.firewall.isPending ? 'Updating…' : access.data?.state ?? (access.isLoading ? 'Checking…' : 'Unavailable')}</small>}
      {saved.roles?.hubEnabled && access.data?.broader &&
        <Text size="xs" c="orange.3">An existing rule allows broader access. Review it in Windows Firewall.</Text>}
    </div>}
    {!host && !saved.roles?.hubEnabled && (draft.firewall.isError ||
      draft.firewall.data?.state === 'Removal pending' || draft.firewall.data?.state === 'Unavailable') &&
      <div className={styles.connection}>
        <Text size="xs" c="orange.3">Could not confirm firewall rule removal.</Text>
        <Button variant="light" onClick={() => draft.firewall.mutate()}>Retry firewall removal</Button>
      </div>}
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
      <TokenField label="Hub ingest token" isSet={saved.roles?.hubIngestTokenSet}
        value={draft.hubIngestToken} error={fields['roles.hubIngestToken']} onChange={draft.setHubIngestToken} />
      <TokenField label="Hub read token" isSet={saved.roles?.hubReadTokenSet}
        value={draft.hubReadToken} error={fields['roles.hubReadToken']} onChange={draft.setHubReadToken} />
    </details>}
  </>;
}

function remoteBlockReason(node: GraphNode, status?: RemoteConfigStatus): { badge: string; message: string } | null {
  if (!status || status.access === 'offline') {
    return { badge: 'Offline', message: 'Reconnect to the Hub to inspect or change remote device settings.' };
  }
  if (status.access === 'denied') {
    return {
      badge: 'Management token required',
      message: 'Enter the Hub management token in This PC → Remote updates (over HTTPS or loopback) to edit remote devices.',
    };
  }
  if (status.access === 'local' && !node.remote) {
    return { badge: 'Unavailable', message: 'Remote configuration requires an active Hub management connection.' };
  }
  const state = node.remote?.state ?? (node.status === 'offline' ? 'offline' : 'unsupported');
  switch (state) {
    case 'ready':
      return null;
    case 'offline':
      return { badge: 'Offline', message: 'This device is offline. Settings can only be edited while it is connected.' };
    case 'disabled':
      return {
        badge: 'Not permitted',
        message: 'Remote configuration is disabled on this device. Enable Allow remote configuration on the device first.',
      };
    case 'conflict':
      return { badge: 'ID conflict', message: 'Multiple connected devices share this ID. Resolve the duplicate ID on the device.' };
    default:
      return { badge: 'Unsupported', message: 'This device does not support remote configuration.' };
  }
}

function RemoteEditor({ initial, initialDone = false, onDirty, onPreview, onSaved, onBack }: {
  initial: RemoteConfigView;
  initialDone?: boolean;
  onDirty?: () => void;
  onPreview: (preview: RemotePreview | null) => void;
  onSaved: (view: RemoteConfigView) => void;
  onBack: () => void;
}) {
  const save = useSaveRemoteConfig();
  const [saved, setSaved] = useState(initial);
  const [nodeName, setNodeName] = useState(initial.nodeName);
  const [collectorEnabled, setCollectorEnabled] = useState(initial.collectorEnabled);
  const [collectLimits, setCollectLimits] = useState(initial.collectLimits);
  const [hubEnabled, setHubEnabled] = useState(initial.hubEnabled);
  const [hubName, setHubName] = useState(initial.hubName ?? '');
  const [hubListen, setHubListen] = useState(initial.hubListen || '0.0.0.0:17321');
  const [hubIngestToken, setHubIngestToken] = useState('');
  const [hubReadToken, setHubReadToken] = useState('');
  const [hubUpdateToken, setHubUpdateToken] = useState('');
  const [clearHubUpdateToken, setClearHubUpdateToken] = useState(false);
  const [upstreamEnabled, setUpstreamEnabled] = useState(!!initial.upstreamEnabled);
  const [displayEnabled, setDisplayEnabled] = useState(!!initial.displayEnabled);
  const [displaySource, setDisplaySource] = useState(initial.displaySource === 'Local' ? 'Local' : 'Hub');
  const [done, setDone] = useState(initialDone);

  const isAgent = saved.kind === 'agent';
  const active = collectorEnabled || hubEnabled;
  const effectiveUpstream = active && upstreamEnabled;
  const canDisplayUpstream = !!saved.upstreamReadSet;
  const canDisplay = canDisplayUpstream || active;
  const effectiveDisplay = displayEnabled && canDisplay;
  const targetDisplaySource = hubEnabled && canDisplayUpstream ? displaySource
    : canDisplayUpstream ? 'Hub'
    : 'Local';
  const effectiveDisplaySource = effectiveDisplay ? targetDisplaySource : '';
  const keepsParentLink = isAgent
    ? (saved.hubEnabled || collectorEnabled)
    : (effectiveUpstream || (effectiveDisplay && effectiveDisplaySource === 'Hub' && canDisplayUpstream));

  const dirty = nodeName !== saved.nodeName ||
    collectorEnabled !== saved.collectorEnabled ||
    collectLimits !== saved.collectLimits ||
    (!isAgent && (
      hubEnabled !== saved.hubEnabled ||
      hubName !== (saved.hubName ?? '') ||
      hubListen !== (saved.hubListen || '0.0.0.0:17321') ||
      hubIngestToken !== '' ||
      hubReadToken !== '' ||
      hubUpdateToken !== '' ||
      clearHubUpdateToken ||
      effectiveUpstream !== !!saved.upstreamEnabled ||
      effectiveDisplay !== !!saved.displayEnabled ||
      (effectiveDisplay && effectiveDisplaySource !== (saved.displaySource || 'Hub'))
    ));

  useEffect(() => {
    if (!dirty) {
      onPreview(null);
      return;
    }
    onPreview({
      targetId: saved.targetId,
      nodeName,
      collectorEnabled,
      hubEnabled: isAgent ? saved.hubEnabled : hubEnabled,
      upstreamEnabled: isAgent ? undefined : effectiveUpstream,
      displayEnabled: isAgent ? undefined : effectiveDisplay,
      displaySource: isAgent ? undefined : effectiveDisplaySource,
    });
  }, [
    dirty, onPreview, saved.targetId, saved.hubEnabled, isAgent,
    nodeName, collectorEnabled, hubEnabled, effectiveUpstream, effectiveDisplay, effectiveDisplaySource,
  ]);
  useEffect(() => () => onPreview(null), [onPreview]);

  const fields = save.error ? publicError(save.error).fieldErrors ?? {} : {};
  const hubError = Object.keys(fields).some(key => key.startsWith('hub'));

  function markEdited<T>(setter: (v: T) => void) {
    return (value: T) => { setter(value); setDone(false); onDirty?.(); };
  }

  async function submit() {
    setDone(false);
    try {
      const updated = await save.mutateAsync({
        targetId: saved.targetId,
        instance: saved.instance,
        nodeName,
        collectorEnabled,
        collectLimits,
        hubEnabled: isAgent ? saved.hubEnabled : hubEnabled,
        hubName: isAgent ? '' : hubName,
        hubListen: isAgent ? '' : hubListen,
        hubIngestToken: !isAgent && hubEnabled ? hubIngestToken : '',
        hubReadToken: !isAgent && hubEnabled ? hubReadToken : '',
        hubUpdateToken: !isAgent && hubEnabled ? hubUpdateToken : '',
        clearHubUpdateToken: !isAgent && hubEnabled && clearHubUpdateToken,
        upstreamEnabled: isAgent ? false : effectiveUpstream,
        displayEnabled: isAgent ? false : effectiveDisplay,
        displaySource: isAgent ? '' : effectiveDisplaySource,
      });
      setSaved(updated);
      setNodeName(updated.nodeName);
      setCollectorEnabled(updated.collectorEnabled);
      setCollectLimits(updated.collectLimits);
      setHubEnabled(updated.hubEnabled);
      setHubName(updated.hubName ?? '');
      setHubListen(updated.hubListen || '0.0.0.0:17321');
      setHubIngestToken('');
      setHubReadToken('');
      setHubUpdateToken('');
      setClearHubUpdateToken(false);
      setUpstreamEnabled(!!updated.upstreamEnabled);
      setDisplayEnabled(!!updated.displayEnabled);
      setDisplaySource(updated.displaySource === 'Local' ? 'Local' : 'Hub');
      setDone(true);
      onSaved(updated);
    } catch {
      // Keep user input intact; save.error renders via ErrorNotice.
    }
  }

  return <>
    <fieldset disabled={save.isPending}>
      <div className={styles.fields}>
        <TextInput label="Node name" value={nodeName} error={fields.nodeName}
          onChange={event => markEdited(setNodeName)(event.currentTarget.value)} />
        <label className={styles.toggle}>
          <span>Collector<small>Collect usage on this device.</small></span>
          <SwitchButton role="switch" label="Collector" checked={collectorEnabled ? 'true' : 'false'}
            disabled={isAgent && !saved.hubEnabled}
            onClick={() => markEdited(setCollectorEnabled)(!collectorEnabled)} />
        </label>
        {collectorEnabled && <label className={styles.toggle}>
          <span>Collect limits<small>Poll provider usage limits on this device.</small></span>
          <SwitchButton role="switch" label="Collect limits" checked={collectLimits ? 'true' : 'false'}
            onClick={() => markEdited(setCollectLimits)(!collectLimits)} />
        </label>}
        {isAgent ? <div className={styles.connection}>
          <Text size="xs" c="dimmed">
            {saved.hubEnabled
              ? 'This agent runs a Hub. Hub listen address, tokens, upstream link, and remote permission are managed in its config file.'
              : 'Upstream link, tokens, and remote permission are managed in this agent config file.'}
          </Text>
        </div> : <>
          <label className={styles.toggle}>
            <span>Hub<small>Accept usage from other devices.</small></span>
            <SwitchButton role="switch" label="Hub" checked={hubEnabled ? 'true' : 'false'}
              onClick={() => markEdited(setHubEnabled)(!hubEnabled)} />
          </label>
          <div className={styles.connection}>
            <label className={styles.toggle}>
              <span>Usage upload<small>{active ? 'Send usage to its parent Hub.' : 'Enable Collector or Hub first.'}</small></span>
              <SwitchButton role="switch" label="Usage upload" checked={effectiveUpstream ? 'true' : 'false'}
                disabled={!active} onClick={() => markEdited(setUpstreamEnabled)(!upstreamEnabled)} />
            </label>
            {fields.upstreamEnabled && <Text size="xs" c="red">{fields.upstreamEnabled}</Text>}
            <Text size="xs" c="dimmed">Parent Hub URL and tokens can only be changed on the device itself.</Text>
          </div>
          <div className={styles.connection}>
            <label className={styles.toggle}>
              <span>Display<small>{canDisplay
                ? (effectiveDisplay ? 'Showing usage from ' : 'Show usage from ') +
                  (targetDisplaySource === 'Hub' ? 'Upstream Hub.' : hubEnabled ? 'This Hub.' : 'Local Collector.')
                : 'Enable Collector or Hub first.'}</small></span>
              <SwitchButton role="switch" label="Display" checked={effectiveDisplay ? 'true' : 'false'}
                disabled={!canDisplay} onClick={() => markEdited(setDisplayEnabled)(!displayEnabled)} />
            </label>
            {effectiveDisplay && hubEnabled && canDisplayUpstream && <div>
              <span className={styles.sourceLabel}>Display source</span>
              <SegmentedControl fullWidth aria-label="Display source" value={displaySource}
                data={[{ value: 'Local', label: 'This Hub' }, { value: 'Hub', label: 'Upstream Hub' }]}
                onChange={value => markEdited(setDisplaySource)(value === 'Local' ? 'Local' : 'Hub')} />
            </div>}
          </div>
          {!keepsParentLink && <Text size="xs" c="yellow">
            Keep Usage upload or Upstream Hub display enabled so this device stays connected to its parent Hub.
          </Text>}
          {hubEnabled && <details className={styles.advanced} open={hubError}>
            <summary>Advanced settings</summary>
            <TextInput label="Hub name" description="Leave blank to use the node name." value={hubName}
              placeholder={nodeName || saved.nodeName} error={fields.hubName}
              onChange={event => markEdited(setHubName)(event.currentTarget.value)} />
            <TextInput label="Listen address" placeholder="0.0.0.0:17321" value={hubListen} error={fields.hubListen}
              onChange={event => markEdited(setHubListen)(event.currentTarget.value)} />
            <TokenField label="Hub ingest token" isSet={saved.hubIngestTokenSet}
              value={hubIngestToken} error={fields.hubIngestToken} onChange={markEdited(setHubIngestToken)} />
            <TokenField label="Hub read token" isSet={saved.hubReadTokenSet}
              value={hubReadToken} error={fields.hubReadToken} onChange={markEdited(setHubReadToken)} />
            {!clearHubUpdateToken && <TokenField label="Hub update token" isSet={saved.hubUpdateTokenSet}
              value={hubUpdateToken} error={fields.hubUpdateToken} onChange={markEdited(setHubUpdateToken)} />}
            {saved.hubUpdateTokenSet && <Button size="compact-xs" variant="subtle" onClick={() => {
              markEdited(setHubUpdateToken)(''); markEdited(setClearHubUpdateToken)(!clearHubUpdateToken);
            }}>{clearHubUpdateToken ? 'Undo removal' : 'Remove Hub update token'}</Button>}
          </details>}
        </>}
        <Button variant="light" onClick={onBack}>Back to this PC</Button>
      </div>
    </fieldset>
    <div className={styles.save}>
      <ErrorNotice error={save.error} />
      <Group justify="space-between" gap="xs">
        <span role="status">{dirty ? 'Unsaved changes' : done && 'Saved.'}</span>
        <Button loading={save.isPending} onClick={() => void submit()}>Save</Button>
      </Group>
    </div>
  </>;
}

function RemoteInspector({ node, fleetStatus, onPreview, onSaved, onBack }: {
  node: GraphNode;
  fleetStatus?: RemoteConfigStatus;
  onPreview: (preview: RemotePreview | null) => void;
  onSaved: (view: RemoteConfigView) => void;
  onBack: () => void;
}) {
  const [justSaved, setJustSaved] = useState(false);
  const blocked = remoteBlockReason(node, fleetStatus);
  const targetId = node.remote?.id ?? node.targetId;
  const instance = node.remote?.instance ?? '';
  const query = useRemoteConfig(targetId, instance, !blocked && !!targetId);

  if (blocked) {
    return <div className={styles.fields}>
      <Badge variant="light" color={blocked.badge === 'Offline' ? 'gray' : 'yellow'} w="fit-content">{blocked.badge}</Badge>
      <Text size="sm">{blocked.message}</Text>
      <Button variant="light" onClick={onBack}>Back to this PC</Button>
    </div>;
  }
  if (query.isPending) {
    return <div className={styles.fields}>
      <Text size="sm" c="dimmed">Loading device settings…</Text>
      <Button variant="light" onClick={onBack}>Back to this PC</Button>
    </div>;
  }
  if (query.isError || !query.data) {
    return <div className={styles.fields}>
      <ErrorNotice error={query.error} />
      <Group gap="xs">
        <Button variant="light" onClick={() => void query.refetch()}>Retry</Button>
        <Button variant="subtle" onClick={onBack}>Back to this PC</Button>
      </Group>
    </div>;
  }
  return <RemoteEditor
    key={query.data.targetId + ':' + query.data.instance}
    initial={query.data}
    initialDone={justSaved}
    onDirty={() => setJustSaved(false)}
    onPreview={onPreview}
    onSaved={view => { setJustSaved(true); onSaved(view); }}
    onBack={onBack}
  />;
}

const periods = ['Today', 'This month', 'All time'];

function demoConnection(period: string, nodeId: string): Connection {
  const [local, other, total] = [
    [1200000, 3800000, 5000000],
    [24000000, 76000000, 100000000],
    [400000000, 850000000, 1250000000],
  ][periods.indexOf(period)];
  return {
    listenOK: null,
    source: 'Hub', hubId: 'demo', hubName: 'Demo Hub', readOK: true, sendOK: true, collectOK: true,
    todayTokens: total, localTodayTokens: local,
    devices: [
      { nodeId, nodeName: 'Demo PC', todayTokens: local, status: 'online' },
      { nodeId: 'other', nodeName: 'Laptop', todayTokens: other, status: 'online', displaySource: 'parent' },
    ],
  };
}

function Canvas({ draft: savedDraft }: { draft: Draft }) {
  const mock = useQuery(appInfo()).data?.uiMock;
  const draft = mock ? { ...savedDraft, source: 'Hub', upstreamEnabled: true } : savedDraft;
  const query = useConnection(draft.saved.generation, true);
  const fleetQuery = useRemoteConfigStatus(true);
  const { network, start, busy } = useDeviceUpdate();
  const { dirty } = useExit();
  const view = network.data;
  const [period, setPeriod] = useState('Today');
  const data = mock ? demoConnection(period, draft.nodeId) : !query.isError && query.data?.source === draft.saved.source ? query.data : undefined;
  const map = useRef<HTMLDivElement>(null);
  const [selectedId, setSelectedId] = useState<string>('pc');
  const [hubTab, setHubTab] = useState<'connection' | 'device'>('connection');
  const [remotePreview, setRemotePreview] = useState<RemotePreview | null>(null);
  const [savedRemotes, setSavedRemotes] = useState<Record<string, RemotePreview>>({});

  const overrides = useMemo(() => {
    if (!remotePreview) return savedRemotes;
    return { ...savedRemotes, [remotePreview.targetId]: remotePreview };
  }, [savedRemotes, remotePreview]);

  const graph = connectionGraph(draft, data, fleetQuery.data, overrides);
  const versions = new Map(graph.nodes.map(item => [item, nodeVersion(item, view)]));
  const pc = graph.nodes.find(node => node.local)!;
  const active = graph.nodes.find(node => node.id === selectedId) ?? pc;
  const isUpstreamRoot = active.id === 'root';
  const showRemote = !active.local && (!isUpstreamRoot || hubTab === 'device');
  const error = draft.errorFor('connection');
  useEffect(() => {
    if (error && Object.keys(draft.fields).some(key => /^roles\.(node|hub)/.test(key))) setSelectedId('pc');
  }, [error, draft.fields]);

  function selectNode(node: GraphNode) {
    setSelectedId(node.id);
    if (node.id === 'root') setHubTab('connection');
  }

  function handleRemoteSaved(view: RemoteConfigView) {
    setSavedRemotes(prev => ({
      ...prev,
      [view.targetId]: {
        targetId: view.targetId,
        nodeName: view.nodeName,
        collectorEnabled: view.collectorEnabled,
        hubEnabled: view.hubEnabled,
        upstreamEnabled: view.upstreamEnabled,
        displayEnabled: view.displayEnabled,
        displaySource: view.displaySource,
      },
    }));
  }

  const isPreview = draft.connectionDirty || remotePreview !== null;
  const header = <>
    <h2>Connection settings</h2>
    <NativeSelect aria-label="Token period" size="xs" w={115} data={periods} value={period}
      onChange={event => setPeriod(event.currentTarget.value)} />
    <span>{isPreview ? 'Preview' : data?.readOK === false && data.todayTokens != null
      ? 'Last known usage' : 'Tokens'}</span>
    <span className={flow.hint}>Scroll to zoom · Drag to pan</span>
    <ReplayFlow map={map} />
  </>;

  const inspectorLabel = active.local ? 'This PC' : showRemote ? 'Remote device' : 'Hub connection';
  const panelSubtitle = active.local
    ? 'This PC'
    : !showRemote
      ? 'Hub connection'
      : active.remote?.kind === 'agent'
        ? (active.roles.Hub !== undefined ? 'Hub agent' : 'Remote agent')
        : 'Remote device';

  return <section className={flow.flow + ' ' + styles.canvas} aria-label="Connection settings">
    <div className={styles.layout}>
      <div className={styles.diagram}>
        <div ref={map} className={flow.map + ' ' + styles.map}>
          <NetworkMap key={draft.saved.source} graph={graph} onSelect={selectNode} selected={active.id}
            header={header} preview={isPreview}
            renderUpdate={item => <NodeUpdate name={item.title} device={versions.get(item)!}
              busy={busy || dirty || isPreview || network.isError || !!view?.job?.running}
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
          {isUpstreamRoot && <SegmentedControl fullWidth size="xs" mt="xs" aria-label="Hub inspector mode"
            value={hubTab}
            data={[
              { value: 'connection', label: "This PC's connection" },
              { value: 'device', label: 'Device settings' },
            ]}
            onChange={value => setHubTab(value === 'device' ? 'device' : 'connection')} />}
        </div>
        {showRemote ? (
          <RemoteInspector
            key={active.id}
            node={active}
            fleetStatus={fleetQuery.data}
            onPreview={setRemotePreview}
            onSaved={handleRemoteSaved}
            onBack={() => setSelectedId('pc')}
          />
        ) : <>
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
                  <Button variant="light" onClick={() => setSelectedId('pc')}>Back to this PC</Button></>}
            </div>
          </fieldset>
          <div className={styles.save}>
            <ErrorNotice error={error} />
            <Group justify="space-between" gap="xs">
              <span role="status">{draft.connectionDirty ? 'Unsaved changes' : draft.done && 'Saved.'}</span>
              <Button loading={draft.saving} onClick={draft.submitConnection}>Save</Button>
            </Group>
          </div>
        </>}
      </aside>
    </div>
  </section>;
}

export function ConnectionCanvas() {
  const draft = useSettingsDraft();
  return draft && <Canvas draft={draft} />;
}
