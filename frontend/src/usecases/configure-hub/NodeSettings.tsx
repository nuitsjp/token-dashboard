import { useRef, useState } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { Badge, Button, Checkbox, Group, Modal, NativeSelect, SegmentedControl, Text, TextInput } from '@mantine/core';
import type { RemoteConfigSave, RemoteConfigView } from '@bindings/token-monitor-turzx/internal/fleet/models';
import { copyConnectionString, getHubAccess, testConnection } from '../../features/settings/queries';
import { copyRemoteConnectionString, testRemoteConnection, useSaveRemoteConfig } from '../../features/remote-config/queries';
import { SwitchButton } from '../../shared/SwitchButton';
import { publicError, type PublicError } from '../../shared/errors';
import { useDraftDirty } from '../../shared/ExitContext';
import type { Draft } from './SettingsDraft';
import { parseConnectionString } from './ConnectionString';
import styles from './ConnectionCanvas.module.css';

type Change = Partial<RemoteConfigSave>;
type Commit = (change: Change, profiles?: number) => Promise<boolean>;

function Toggle({ label, hint, checked, disabled, onClick }: {
  label: string; hint?: string; checked?: boolean; disabled?: boolean; onClick: () => void;
}) {
  return <label className={styles.toggle}>
    <span>{label}{hint && <small>{hint}</small>}</span>
    <SwitchButton role="switch" label={label} checked={checked ? 'true' : 'false'} disabled={disabled} onClick={onClick} />
  </label>;
}

function NameField({ label, value, error, onSave }: {
  label: string; value: string; error?: string; onSave: (name: string) => Promise<boolean>;
}) {
  const [edit, setEdit] = useState<string>();
  const original = useRef(value);
  return <TextInput label={label} value={edit ?? value} error={error}
    description={label === 'Hub name' ? 'Leave blank to use the node name.' : undefined}
    onFocus={() => { original.current = value; setEdit(edit ?? value); }}
    onChange={event => setEdit(event.currentTarget.value)}
    onKeyDown={event => {
      if (event.key === 'Enter' && !event.nativeEvent.isComposing) event.currentTarget.blur();
    }}
    onBlur={async event => {
      const next = event.currentTarget.value;
      if (next === original.current || next === value || await onSave(next)) setEdit(undefined);
    }} />;
}

function TokenField({ label, isSet, env, value, error, onChange }: {
  label: string; isSet?: boolean; env?: boolean; value?: string; error?: string; onChange: (value: string) => void;
}) {
  return <TextInput type="password" autoComplete="off" aria-label={label} value={value ?? ''} disabled={env} error={error}
    label={<Group gap="xs" component="span">{label}
      <Badge size="sm" variant="light" color={isSet || env ? 'green' : 'gray'}>{env ? 'Set (env)' : isSet ? 'Set' : 'Not set'}</Badge>
    </Group>}
    placeholder={env ? 'Managed by environment variable' : isSet ? 'Blank keeps saved token' : 'Enter token'}
    onChange={event => onChange(event.currentTarget.value)} />;
}

function Actions({ cancel, save }: { cancel: () => void; save: () => void }) {
  return <Group justify="flex-end" gap="xs" className={styles.actions}>
    <Button variant="subtle" onClick={cancel}>Cancel</Button>
    <Button onClick={save}>Save</Button>
  </Group>;
}

function addressOption(item: { address: string; adapter: string }) {
  return { label: item.adapter + ' · ' + new URL(item.address).hostname, value: item.address };
}

function HubAccess({ view, local, dirty, commit, firewall }: { firewall: boolean; commit: Commit; view: RemoteConfigView; local?: Draft; dirty: boolean }) {
  const [selected, setSelected] = useState('');
  const [display, setDisplay] = useState(true);
  const [result, setResult] = useState('');
  const [copying, setCopying] = useState(false);
  const access = useQuery({ queryKey: ['hub-access'], queryFn: () => getHubAccess(false), enabled: !!local, staleTime: 5000 });
  const choices = (local ? access.data?.addresses : view.inviteAddresses) ?? [];
  const address = choices.find(item => item.address === selected)?.address ?? choices[0]?.address;
  const canRead = view.canInviteRead || view.hubReadTokenSet;
  const hint = dirty ? 'Save changes before inviting a device.'
    : local && access.isLoading ? 'Checking addresses…' : !address ? 'Use a listen address reachable from another device.' : '';
  async function copy() {
    if (!address) return;
    setCopying(true);
    try {
      if (local) await copyConnectionString(true, address, !!canRead && display);
      else await copyRemoteConnectionString(view.targetId, view.instance, address, !!canRead && display);
      setResult('Copied. Paste on the new device.');
    } catch (error) {
      setResult(publicError(error).message);
    } finally {
      setCopying(false);
    }
  }
  return <>
    {local && firewall && <>
      <b>Windows Firewall</b>
      <Group gap="sm">
        {([['Private', 2], ['Domain', 1], ['Public', 4]] as const).map(([name, mask]) =>
          <Checkbox key={name} size="xs" label={name} checked={!!(local.profiles & mask)}
            onChange={() => void commit({}, local.profiles ^ mask)} />)}
      </Group>
      <small>Allow inbound TCP on the selected networks. Changes may require administrator approval.</small>
      <small role="status">Firewall · {local.firewall.isPending ? 'Updating…' : access.data?.state ?? (access.isLoading ? 'Checking…' : 'Unavailable')}</small>
      {access.data?.broader && <Text size="xs" c="orange.3">An existing rule allows broader access. Review it in Windows Firewall.</Text>}
    </>}
    <div className={styles.connection}>
      <b>Invite another device</b>
      {hint ? <small>{hint}</small> : <>
        <NativeSelect label="Connection address" disabled={copying} value={address}
          onChange={event => { setSelected(event.currentTarget.value); setResult(''); }}
          data={[...choices.filter(item => !item.virtual).map(addressOption),
            ...(choices.some(item => item.virtual) ? [{ group: 'Other network addresses', items: choices.filter(item => item.virtual).map(addressOption) }] : [])]} />
        <small className={styles.destination}>{address}</small>
        {canRead ? <SegmentedControl fullWidth size="xs" aria-label="Device access" disabled={copying}
          data={['Upload only', 'Upload & display']} value={display ? 'Upload & display' : 'Upload only'}
          onChange={value => { setDisplay(value === 'Upload & display'); setResult(''); }} />
          : <small>Upload only</small>}
        <small>Includes saved tokens. Share only with trusted devices.</small>
        <Button loading={copying} onClick={copy}>Copy connection string</Button>
        {result && <small role="status">{result}</small>}
      </>}
    </div>
  </>;
}

function Connect({ view, local, commit, close }: {
  view: RemoteConfigView; local: boolean; commit: Commit; close: () => void;
}) {
  const [text, setText] = useState('');
  const info = parseConnectionString(text.trim());
  const test = useMutation({ mutationFn: async () => {
    if (!info) return;
    const { address, send, read } = info;
    return local ? testConnection(address, send, read ?? '')
      : testRemoteConnection(view.targetId, view.instance, address, send, read ?? '');
  } });
  async function connect() {
    if (!info) return;
    const read = view.kind === 'desktop' && info.read;
    if (await commit({
      upstreamEnabled: true, upstreamUrl: info.address, upstreamToken: view.upstreamTokenEnv ? '' : info.send,
      upstreamReadToken: read || '', displayEnabled: !!read || (view.kind === 'desktop' && view.hubEnabled),
      displaySource: read ? 'Hub' : 'Local',
    })) close();
  }
  return <>
    <TextInput type="password" autoComplete="off" label="Connection string" placeholder="Paste a connection string"
      value={text} onChange={event => { setText(event.currentTarget.value); test.reset(); }}
      error={text && !info ? 'Enter a valid Hub connection string.' : undefined} />
    {info && <>
      <div className={styles.review}><b>{info.address}</b>
        <span>{info.read && view.kind === 'desktop' ? 'Upload & display' : 'Upload only'}</span>
      </div>
      <Button variant="light" loading={test.isPending} onClick={() => test.mutate()}>Test connection</Button>
      {(test.data || test.isError) && <Text size="sm" role="status" c={test.data === 'Connected' ? 'teal.3' : 'orange.3'}>
        {test.data ?? 'Connection failed'}
      </Text>}
    </>}
    <div className={styles.actions}>
      <Button variant="subtle" onClick={close}>Cancel</Button>
      <Button disabled={!info || test.isPending} onClick={connect}>Connect</Button>
    </div>
  </>;
}

// Only committed values enter a request. The two forms supply their own edits on Save.
function request(view: RemoteConfigView, change: Change): RemoteConfigSave {
  const next = { ...view, ...change };
  const active = next.collectorEnabled || next.hubEnabled;
  const upload = active && !!next.upstreamEnabled;
  const readOnly = !view.hubEnabled && !view.collectorEnabled && view.displaySource === 'Hub' && view.displayEnabled;
  const canRead = !!next.upstreamReadToken || (view.upstreamReadSet &&
    next.upstreamUrl?.trim().replace(/\/$/, '') === view.upstreamUrl?.replace(/\/$/, ''));
  const parent = (!active && readOnly) || (upload && canRead && (next.displaySource === 'Hub' || !next.hubEnabled));
  const display = view.kind === 'desktop' && !!next.displayEnabled && !!(active || readOnly) &&
    !!(parent || next.hubEnabled || (!upload && next.collectorEnabled));
  return {
    targetId: view.targetId, instance: view.instance, nodeName: next.nodeName,
    collectorEnabled: next.collectorEnabled, collectLimits: next.collectLimits,
    hubEnabled: next.hubEnabled, hubName: next.hubName ?? '', hubListen: next.hubListen || '',
    hubIngestToken: change.hubIngestToken ?? '', hubReadToken: change.hubReadToken ?? '',
    upstreamEnabled: upload, upstreamUrl: next.upstreamUrl ?? '', upstreamToken: change.upstreamToken ?? '',
    ...(view.kind === 'desktop' && { upstreamReadToken: change.upstreamReadToken ?? '',
      displayEnabled: display, displaySource: display && parent ? 'Hub' : 'Local' }),
  };
}

export function NodeSettings({ view, local, onBack }: { view: RemoteConfigView; local?: Draft; onBack?: () => void }) {
  const remote = useSaveRemoteConfig();
  const locking = useRef(false);
  const [error, setError] = useState<PublicError>();
  const [confirm, setConfirm] = useState<Change>();
  const [hub, setHub] = useState<Pick<Change, 'hubListen' | 'hubIngestToken' | 'hubReadToken'>>({});
  const [details, setDetails] = useState<Pick<Change, 'upstreamUrl' | 'upstreamToken' | 'upstreamReadToken'>>({});
  const [startingUpload, setSetup] = useState(false);
  const [connecting, setConnecting] = useState(false);
  const busy = local ? local.saving : remote.isPending;
  const firewall = !!local && /Windows/i.test(navigator.userAgent);
  const desktop = view.kind === 'desktop';
  const { hubEnabled: host, collectorEnabled: collect, upstreamEnabled: send, displayEnabled: display } = view;
  const reading = display && view.displaySource === 'Hub';
  const active = host || collect;
  const setup = startingUpload && !send && active;
  const listen = view.hubListen || '0.0.0.0:17321';
  const url = view.upstreamUrl ?? '';
  const changedUrl = (details.upstreamUrl ?? url).trim().replace(/\/$/, '') !== url.replace(/\/$/, '');
  const hubDirty = !!(hub.hubIngestToken || hub.hubReadToken || (hub.hubListen ?? listen) !== listen);
  const detailsDirty = !!(details.upstreamToken || details.upstreamReadToken || (details.upstreamUrl ?? url) !== url);
  useDraftDirty(hubDirty || detailsDirty);

  function field(name: string) {
    const fields = error?.fieldErrors;
    return fields?.[name] || fields?.['roles.' + name];
  }
  function resetUpload() {
    setSetup(false);
    setConnecting(false);
    setDetails({});
    setError(undefined);
  }
  async function commit(change: Change, profiles?: number) {
    if (locking.current || busy) return false;
    locking.current = true;
    setError(undefined);
    const next = request(view, change);
    try {
      if (local) await local.saveConnection(next, profiles);
      else await remote.mutateAsync(next);
      if (!next.hubEnabled) setHub({});
      if ((!next.collectorEnabled && !next.hubEnabled) || (send && !next.upstreamEnabled) || (reading && !next.upstreamEnabled && next.displaySource !== 'Hub')) resetUpload();
      return true;
    } catch (cause) {
      setError(publicError(cause));
      return false;
    } finally {
      locking.current = false;
    }
  }
  function changeRole(change: Change) {
    const next = request(view, change);
    if ((host && !next.hubEnabled) || (send && !next.upstreamEnabled) ||
      (reading && !next.upstreamEnabled && next.displaySource !== 'Hub')) {
      setConfirm(change);
    } else void commit(change);
  }
  const stopping = confirm?.hubEnabled === false;
  const after = confirm && request(view, confirm);
  const losesParent = after && (send || reading) && !after.upstreamEnabled && after.displaySource !== 'Hub';
  const canDisplay = reading || host || (send ? !!view.upstreamReadSet : collect);
  const destination = reading || (!host && send) ? 'Upstream Hub' : host ? 'This Hub' : 'Local Collector';
  const credentials = <>
    <TextInput label="Hub URL" placeholder="https://hub.example.com" value={details.upstreamUrl ?? url}
      error={field('upstreamUrl') || field('url')} onChange={event => setDetails({ ...details, upstreamUrl: event.currentTarget.value })} />
    {(setup || send) && <TokenField label="Send token" env={view.upstreamTokenEnv} isSet={view.upstreamTokenSet && !changedUrl}
      value={details.upstreamToken} error={field('upstreamToken')} onChange={upstreamToken => setDetails({ ...details, upstreamToken })} />}
    {desktop && <TokenField label="Read token" isSet={view.upstreamReadSet && !changedUrl} value={details.upstreamReadToken}
      error={field('upstreamReadToken') || field('token')} onChange={upstreamReadToken => setDetails({ ...details, upstreamReadToken })} />}
    {(setup || detailsDirty) && <Actions cancel={resetUpload} save={async () => {
      if (await commit({ ...details, upstreamEnabled: setup || !!send })) resetUpload();
    }} />}
  </>;
  return <>
    <fieldset disabled={busy}>
      <div className={styles.fields}>
        {onBack && <Button variant="light" onClick={onBack}>Back to this PC</Button>}
        {error && <Text c="red" role="alert" size="sm">{field('collectorEnabled') || field('hubEnabled') || field('displaySource') || error.message}</Text>}
        <NameField label="Node name" value={view.nodeName} error={field('nodeName')} onSave={nodeName => commit({ nodeName })} />
        <Toggle label="Collector" checked={collect} hint="Collect usage on this device."
          onClick={() => changeRole({ collectorEnabled: !collect })} />
        {collect && <Toggle label="Collect limits" checked={view.collectLimits}
          onClick={() => void commit({ collectLimits: !view.collectLimits })} />}
        <Toggle label="Hub" checked={host} hint="Accept usage from other devices."
          onClick={() => changeRole({ hubEnabled: !host })} />
        {host && <div className={styles.connection}>
          <TextInput label="Listen address" value={hub.hubListen ?? listen} error={field('hubListen')}
            onChange={event => setHub({ ...hub, hubListen: event.currentTarget.value })} />
          <HubAccess view={view} local={local} dirty={hubDirty} commit={commit} firewall={firewall} />
          <details className={styles.advanced}>
            <summary>Advanced settings</summary>
            <NameField label="Hub name" value={view.hubName ?? ''} error={field('hubName')} onSave={hubName => commit({ hubName })} />
            <TokenField label="Hub ingest token" isSet={view.hubIngestTokenSet} env={view.hubIngestTokenEnv}
              value={hub.hubIngestToken} error={field('hubIngestToken')} onChange={hubIngestToken => setHub({ ...hub, hubIngestToken })} />
            <TokenField label="Hub read token" isSet={view.hubReadTokenSet} env={view.hubReadTokenEnv}
              value={hub.hubReadToken} error={field('hubReadToken')} onChange={hubReadToken => setHub({ ...hub, hubReadToken })} />
          </details>
          {hubDirty && <Actions cancel={() => { setHub({}); setError(undefined); }}
            save={async () => { if (await commit(hub)) setHub({}); }} />}
        </div>}
        {!host && local && firewall && (local.firewall.isError || ['Removal pending', 'Unavailable'].includes(local.firewall.data?.state ?? '')) &&
          <div className={styles.connection}>
            <Text size="xs" c="orange.3">Could not confirm firewall rule removal.</Text>
            <Button variant="light" onClick={() => local.firewall.mutate()}>Retry firewall removal</Button>
          </div>}
        <div className={styles.connection}>
          <Toggle label="Usage upload" checked={send || setup} disabled={!active}
            hint={active ? 'Send usage to an upstream Hub.' : 'Enable Collector or Hub first.'}
            onClick={() => {
              if (setup) resetUpload();
              else if (send) changeRole({ upstreamEnabled: false });
              else if (url && view.upstreamTokenSet) void commit({ upstreamEnabled: true });
              else setSetup(true);
            }} />
          {(send || setup || reading) && <>
            {url && <small className={styles.destination}>Upstream Hub · {url}</small>}
            {connecting ? <Connect view={view} local={!!local} commit={commit} close={resetUpload} />
              : <>
                {(send || setup) && <Button size="compact-sm" variant="light" onClick={() => setConnecting(true)}>+ Connect to a Hub</Button>}
                {setup ? credentials : <details className={styles.advanced}>
                  <summary>Connection details</summary>{credentials}
                </details>}
              </>}
          </>}
        </div>
        {desktop && <div className={styles.connection}>
          <Toggle label="Display" checked={display} disabled={!canDisplay}
            hint={canDisplay ? (display ? 'Showing usage from ' : 'Show usage from ') + destination + '.'
              : send ? 'Add a read token to view Hub totals.' : 'Enable Collector or Hub first.'}
            onClick={() => changeRole({ displayEnabled: !display })} />
          {display && host && send && view.upstreamReadSet && url && <div>
            <span className={styles.sourceLabel}>Display source</span>
            <SegmentedControl fullWidth aria-label="Display source" value={view.displaySource}
              data={[{ value: 'Local', label: 'This Hub' }, { value: 'Hub', label: 'Upstream Hub' }]}
              onChange={displaySource => changeRole({ displaySource })} />
          </div>}
        </div>}
      </div>
    </fieldset>
    <Modal opened={!!confirm} onClose={() => setConfirm(undefined)} centered
      title={stopping ? 'Stop Hub on ' + view.nodeName + '?' : 'Disconnect from upstream Hub?'}>
      {stopping && <Text>Connected devices will lose access to this Hub.</Text>}
      {losesParent && <Text>This device will disconnect from its parent Hub.</Text>}
      {!local && (stopping || losesParent) && <Text c="orange.3" mt="sm">
        If this disconnects {view.nodeName} from this PC, you cannot reconnect remotely. Reconnect on the device itself.
      </Text>}
      <Group justify="flex-end" mt="lg">
        <Button variant="default" onClick={() => setConfirm(undefined)}>Cancel</Button>
        <Button color="red" disabled={busy} onClick={() => {
          if (confirm) void commit(confirm);
          setConfirm(undefined);
        }}>{stopping ? 'Stop Hub' : 'Disconnect'}</Button>
      </Group>
    </Modal>
  </>;
}
