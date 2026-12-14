import type { ReactNode } from 'react';
import { useEffect, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Alert, Badge, Button, Card, Checkbox, Divider, Group, NumberInput, PasswordInput, Select, Stack, Text, TextInput, Title } from '@mantine/core';
import { ConnectionFlow } from './ConnectionFlow';
import { SwitchButton } from '../../shared/SwitchButton';
import { ErrorNotice } from '../../shared/ErrorNotice';
import { automatic, useSettingsDraft, type Draft } from './SettingsDraft';
import { getSettings } from '../../features/settings/queries';
import { analyticsKey, getAnalytics, subscribeAnalytics, useClearNotifications } from '../../features/analytics/queries';
import styles from './ConfigureHub.module.css';

function Row({ title, hint, children }: { title: ReactNode; hint?: string; children: ReactNode }) {
  return <div className={styles.row}>
    <div><Text component="div" fw={600}>{title}</Text>{hint && <Text size="xs" c="dimmed">{hint}</Text>}</div>
    <div>{children}</div>
  </div>;
}

function ConnectionCard({ icon, title, description, control, children }: {
  icon: string; title: string; description: string; control: ReactNode; children?: ReactNode;
}) {
  return <Card component="section" aria-label={title} withBorder className={styles.connectionCard}>
    <div className={styles.roleHeader}>
      <span className={styles.roleIcon} aria-hidden>
        <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
          <path d={icon} />
        </svg>
      </span>
      <div>
        <Title order={4} size="md">{title}</Title>
        <Text size="sm" c="dimmed">{description}</Text>
      </div>
      {control}
    </div>
    {children && <div className={styles.roleFields}>{children}</div>}
  </Card>;
}

function TokenField({ label, isSet, placeholder, value, error, onChange }: {
  label: string; isSet?: boolean; placeholder: string; value: string; error?: string; onChange: (value: string) => void;
}) {
  return <PasswordInput aria-label={label} autoComplete="off" value={value} error={error}
    label={<Group gap="xs" component="span">
      {label}
      <Badge size="sm" variant="light" color={isSet ? 'green' : 'gray'}>{isSet ? 'Set' : 'Not set'}</Badge>
    </Group>}
    placeholder={isSet ? 'Blank keeps saved token' : placeholder}
    onChange={event => onChange(event.currentTarget.value)} />;
}

export function HubCredentials({ draft, target }: { draft: Draft; target?: 'read' | 'send' }) {
  const { fields, saved, shared, upstreamEnabled: send } = draft;
  const fromHub = draft.source === 'Hub';
  const separate = send && !shared;
  return <>
    {fromHub && target !== 'send' && <>
      <TextInput id="read-url" label="Hub URL" placeholder="https://hub.example.com" value={draft.url}
        error={fields.url} onChange={event => draft.setURL(event.currentTarget.value)} />
      <TokenField label="Read token" isSet={saved.tokenSet} placeholder="Enter the Hub read token"
        value={draft.token} error={fields.token} onChange={draft.setToken} />
    </>}
    {separate && target !== 'read' && <TextInput id="send-url" label="Upstream Hub URL" placeholder="https://hub.example.com"
      value={draft.upstreamUrl} error={fields['roles.upstreamUrl']}
      onChange={event => draft.setUpstreamUrl(event.currentTarget.value)} />}
    {send && (target !== 'read' || shared) && <TokenField label="Send token" isSet={saved.roles?.upstreamTokenSet && !draft.destinationChanged}
      placeholder={draft.destinationChanged && saved.roles?.upstreamTokenSet ? 'Enter the token for the new destination' : 'Enter the Hub ingest token'}
      value={draft.upstreamToken} error={fields['roles.upstreamToken']} onChange={draft.setUpstreamToken} />}
  </>;
}

export function CollectLimitsField({ draft }: { draft: Draft }) {
  const { saving } = draft;
  return <Group gap="sm" className={styles.fullRow}>
    <SwitchButton role="switch" label="Collect usage limits" checked={draft.collectLimits ? 'true' : 'false'} disabled={saving}
      onClick={() => draft.setCollectLimits(!draft.collectLimits)} />
    <Text size="sm">Collect usage limits</Text>
  </Group>;
}

export function ServerFields({ draft }: { draft: Draft }) {
  const { fields, saved } = draft;
  return <>
    <TextInput label="Listen address" placeholder="127.0.0.1:17321" value={draft.hubListen} error={fields['roles.hubListen']}
      onChange={event => draft.setHubListen(event.currentTarget.value)} />
    <TokenField label="Hub ingest token" isSet={saved.roles?.hubIngestTokenSet} placeholder="For devices that send usage"
      value={draft.hubIngestToken} error={fields['roles.hubIngestToken']} onChange={draft.setHubIngestToken} />
    <TokenField label="Hub read token" isSet={saved.roles?.hubReadTokenSet} placeholder="For devices that read usage"
      value={draft.hubReadToken} error={fields['roles.hubReadToken']} onChange={draft.setHubReadToken} />
  </>;
}

export function ConnectionSettings() {
  const draft = useSettingsDraft();
  const [advanced, setAdvanced] = useState(false);
  const [focus, setFocus] = useState('');
  const error = draft?.errorFor('connection');
  const advancedError = error && draft && Object.keys(draft.fields).some(key => /^roles\.(node|hub)/.test(key));
  useEffect(() => {
    if (advancedError) setAdvanced(true);
  }, [advancedError, error]);
  useEffect(() => {
    if (!focus) return;
    const field = document.getElementById(focus);
    field?.scrollIntoView({ block: 'center' });
    field?.focus({ preventScroll: true });
    setFocus('');
  }, [focus]);
  if (!draft) return null;
  const { saving, shared, upstreamEnabled: send, hubEnabled: host } = draft;
  const fromHub = draft.source === 'Hub';
  const separate = send && !shared;
  function editNode(target: 'pc' | 'server' | 'read' | 'send') {
    if (target === 'pc' || target === 'server') setAdvanced(true);
    switch (target) {
      case 'pc': setFocus('local-role'); break;
      case 'server': setFocus('hub-id'); break;
      case 'read': setFocus('read-url'); break;
      case 'send': setFocus(separate ? 'send-url' : 'read-url'); break;
    }
  }
  return <div className={styles.connection}>
    <Group justify="space-between" className={styles.saveHeader}>
      <Title order={2}>Connection settings</Title>
      <Group gap="sm">
        <Text component="span" size="sm" role="status" c={draft.connectionDirty ? 'dimmed' : 'teal.4'}>
          {draft.connectionDirty ? 'Unsaved changes' : draft.done && 'Saved.'}
        </Text>
        <Button loading={saving} onClick={draft.submitConnection}>Save</Button>
      </Group>
    </Group>
    <ErrorNotice error={error} />
    <fieldset disabled={saving} className={styles.connectionForm}>
      <ConnectionFlow draft={draft} onEdit={editNode} />
      {(fromHub || send) && <Card component="section" withBorder className={styles.connectionCard}>
        <Group justify="space-between" gap="xs">
          <Title order={3} size="md">Hub connection</Title>
          <Text size="xs" c="dimmed">{fromHub && send ? draft.sameHub ? 'Read and send' : 'Separate Hubs' : fromHub ? 'Read only' : 'Send only'}</Text>
        </Group>
        <div className={styles.credentials} data-shared={send && shared}>
          <HubCredentials draft={draft} />
        </div>
      </Card>}
      <div className={styles.advanced}>
        <button type="button" aria-expanded={advanced} aria-controls="advanced-settings" className={styles.disclosure}
          onClick={() => setAdvanced(!advanced)}>
          <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" aria-hidden>
            <path d="M3 6h4m4 0h10M3 18h10m4 0h4M3 12h10m4 0h4M8 4v4m8 2v4m0 2v4" />
          </svg>
          Advanced settings
          <span aria-hidden>{host ? 'Built-in Hub on' : 'Device name, forwarding & hosting'}</span>
          <svg viewBox="0 0 20 20" width="17" height="17" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden><path d="m5 8 5 5 5-5" /></svg>
        </button>
        <div id="advanced-settings" hidden={!advanced}>
          <Title order={3} className={styles.roleGroup}>Node &amp; Sync Roles</Title>
          {fromHub && send && <Checkbox label="Use the same Hub as the display source" radius="sm" checked={shared}
            className={styles.sameHub} onChange={event => draft.setUseDisplayHub(event.currentTarget.checked)} />}
          <div id="local-role" tabIndex={-1}>
            <ConnectionCard title="Local collector" icon="M4 4h16v12H4zM2 20h20M8 12v-2m4 2V7m4 5V9"
              description="Include this PC’s usage when sending or hosting."
              control={<SwitchButton role="switch" label="Local collector" checked={draft.collectorEnabled ? 'true' : 'false'} disabled={saving}
                onClick={() => draft.setCollectorEnabled(!draft.collectorEnabled)} />}>
              {draft.collectorEnabled && <>
                <TextInput label="Node ID" placeholder="home-pc" value={draft.nodeId} error={draft.fields['roles.nodeId']}
                  onChange={event => draft.setNodeId(event.currentTarget.value)} />
                <TextInput label="Node name" placeholder="Optional name on the dashboard" value={draft.nodeName}
                  onChange={event => draft.setNodeName(event.currentTarget.value)} />
                <CollectLimitsField draft={draft} />
              </>}
            </ConnectionCard>
          </div>
          <ConnectionCard title="Built-in Hub server" icon="M3 4h18v6H3zM3 14h18v6H3zM7 7h.01M7 17h.01"
            description="Receive usage from other devices on this PC."
            control={<SwitchButton role="switch" label="Built-in Hub" checked={host ? 'true' : 'false'} disabled={saving}
              onClick={() => draft.setHubEnabled(!host)} />}>
            {host && <>
              <TextInput id="hub-id" label="Hub ID" placeholder="work-hub" value={draft.hubId} error={draft.fields['roles.hubId']}
                onChange={event => draft.setHubId(event.currentTarget.value)} />
              <ServerFields draft={draft} />
            </>}
          </ConnectionCard>
        </div>
      </div>
    </fieldset>
  </div>;
}

export function StyleSelect() {
  const draft = useSettingsDraft();
  const settings = useQuery({ ...getSettings(), enabled: !!draft && !draft.saving, refetchInterval: 2_000, retry: false });
  if (!draft) return null;
  const themed = !!draft.saved.themes?.length;
  const compatible = new Set(draft.saved.compatibleThemeIDs ?? []);
  const choices = themed ? draft.saved.themes!.filter(theme => compatible.has(theme.id)).map(theme => ({ value: theme.id, label: theme.name })) : ['Gauges', 'Bars'];
  const value = !themed || compatible.has(draft.style) ? draft.style : null;
  return <Select w={themed ? 360 : 160} maw="100%" miw={0} classNames={{ input: styles.styleInput }} disabled={draft.saving || settings.isError || choices.length === 0} aria-label="Display style" data={choices} value={value} allowDeselect={false} error={draft.fields.limitStyle}
    placeholder={choices.length ? 'Select a compatible style' : 'No compatible styles'}
    onChange={value => { if (value) draft.setStyle(value); }} />;
}

export function ServicePageInterval() {
  const draft = useSettingsDraft();
  const [text, setText] = useState<number | string>('');
  const seconds = draft?.serviceCycleSeconds;
  const saving = draft?.saving;
  useEffect(() => { if (!saving && seconds !== undefined) setText(seconds); }, [seconds, saving]);
  if (!draft?.serviceLayout) return null;
  const commit = (raw: string) => {
    const value = raw.replace(/\s*s$/, '').trim();
    const seconds = /^\d+$/.test(value) ? Number(value) : NaN;
    if (!draft.saving && seconds >= 5 && seconds <= 3600 && seconds !== draft.serviceCycleSeconds) draft.setServiceCycleSeconds(seconds);
    else setText(draft.serviceCycleSeconds);
  };
  return <Stack gap="xs" mb="md">
    <Row title="Page interval" hint="Pages switch automatically when there is more than one page.">
      <NumberInput w={110} aria-label="Page interval" suffix=" s" min={5} max={3600} step={1} clampBehavior="none" hideControls disabled={draft.saving}
        styles={{ input: { textAlign: 'right' } }} error={draft.fields.serviceCycleSeconds}
        value={text} onChange={setText} onBlur={e => commit(e.currentTarget.value)} onKeyDown={e => { if (e.key === 'Enter') commit(e.currentTarget.value); }} />
    </Row>
    <ErrorNotice error={draft.errorFor('service-interval')} />
  </Stack>;
}

export function EditSettings() {
  const draft = useSettingsDraft();
  const queryClient = useQueryClient();
  const analytics = useQuery(getAnalytics());
  const clearNotifications = useClearNotifications();

  const [cycleText, setCycleText] = useState<number | string>('');
  const [awayText, setAwayText] = useState<number | string>('');
  const [warnText, setWarnText] = useState<number | string>(20);
  const [critText, setCritText] = useState<number | string>(5);
  const [costText, setCostText] = useState<number | string>(0);
  const [offlineText, setOfflineText] = useState<number | string>(10);

  const seconds = draft?.cycleSeconds;
  const minutes = draft?.awayMinutes;
  const saving = draft?.saving;
  const notif = draft?.notifications;

  useEffect(() => { if (!saving && seconds !== undefined) setCycleText(seconds); }, [seconds, saving]);
  useEffect(() => { if (!saving && minutes !== undefined) setAwayText(minutes); }, [minutes, saving]);
  useEffect(() => {
    if (!saving && notif) {
      setWarnText(notif.limitWarnPercent);
      setCritText(notif.limitCriticalPercent);
      setCostText(notif.dailyCostLimitUsd);
      setOfflineText(notif.nodeOfflineMinutes);
    }
  }, [notif, saving]);

  useEffect(() => subscribeAnalytics(() => void queryClient.invalidateQueries({ queryKey: analyticsKey })), [queryClient]);

  if (!draft) return null;
  const number = (raw: string) => /\d/.test(raw) ? Number(raw.replace(/\D/g, '')) : NaN;
  const commitCycle = (raw: string) => {
    const value = number(raw);
    if (value >= 5 && value <= 3600 && value !== draft.cycleSeconds) draft.setCycleSeconds(value);
    else setCycleText(draft.cycleSeconds);
  };
  const commitAway = (raw: string) => {
    const value = number(raw);
    if (value >= 1 && value <= 240 && value !== draft.awayMinutes) draft.setAwayMinutes(value);
    else setAwayText(draft.awayMinutes);
  };
  const commitWarn = (raw: string) => {
    const value = number(raw);
    if (value >= 1 && value <= 99 && value !== draft.notifications.limitWarnPercent) draft.setNotifications({ limitWarnPercent: value });
    else setWarnText(draft.notifications.limitWarnPercent);
  };
  const commitCrit = (raw: string) => {
    const value = number(raw);
    if (value >= 1 && value <= 99 && value !== draft.notifications.limitCriticalPercent) draft.setNotifications({ limitCriticalPercent: value });
    else setCritText(draft.notifications.limitCriticalPercent);
  };
  const commitCost = (raw: string) => {
    const cleaned = raw.replace(/[^0-9.]/g, '');
    const value = cleaned === '' ? 0 : Number(cleaned);
    if (!Number.isNaN(value) && value >= 0 && value !== draft.notifications.dailyCostLimitUsd) draft.setNotifications({ dailyCostLimitUsd: value });
    else setCostText(draft.notifications.dailyCostLimitUsd);
  };
  const commitOffline = (raw: string) => {
    const value = number(raw);
    if (value >= 0 && value <= 1440 && value !== draft.notifications.nodeOfflineMinutes) draft.setNotifications({ nodeOfflineMinutes: value });
    else setOfflineText(draft.notifications.nodeOfflineMinutes);
  };

  const alerts = analytics.data?.notifications ?? [];

  return <Stack gap="md">
    <Card component="section" aria-label="9.2-inch settings" withBorder padding="md">
      <Title order={4} mb="sm">9.2-inch only</Title>
      <Row title="Cycle" hint="Show the contracts that do not fit in turn">
        <Group gap="md" wrap="nowrap">
          <SwitchButton role="switch" label="Cycle" checked={draft.cycle ? 'true' : 'false'} disabled={draft.saving} onClick={() => draft.setCycle(!draft.cycle)} />
          <NumberInput w={110} aria-label="Cycle time" suffix=" s" min={5} max={3600} step={1} allowDecimal={false} clampBehavior="strict" hideControls disabled={draft.saving}
            styles={{ input: { textAlign: 'right' } }} error={draft.fields.cycleSeconds}
            value={cycleText} onChange={setCycleText} onBlur={e => commitCycle(e.currentTarget.value)} onKeyDown={e => { if (e.key === 'Enter') commitCycle(e.currentTarget.value); }} />
        </Group>
      </Row>
    </Card>
    <Card component="section" aria-label="Common settings" withBorder padding="md">
      <Title order={4} mb="sm">All displays</Title>
      <Row title="Away time" hint="No input for this long switches the TURZX off">
        <NumberInput w={110} aria-label="Away time" suffix=" min" min={1} max={240} step={1} allowDecimal={false} clampBehavior="strict" hideControls disabled={draft.saving}
          styles={{ input: { textAlign: 'right' } }} error={draft.fields.awayMinutes}
          value={awayText} onChange={setAwayText} onBlur={e => commitAway(e.currentTarget.value)} onKeyDown={e => { if (e.key === 'Enter') commitAway(e.currentTarget.value); }} />
      </Row>
    </Card>
    <Card component="section" aria-label="Desktop widget settings" withBorder padding="md">
      <Title order={4} mb="sm">Desktop widget</Title>
      <Row title="Show desktop widget" hint="Keep an always-on-top mini overlay on the Windows desktop">
        <SwitchButton role="switch" label="Show desktop widget" checked={draft.widget.enabled ? 'true' : 'false'} disabled={draft.saving}
          onClick={() => draft.setWidget({ enabled: !draft.widget.enabled })} />
      </Row>
      <Row title="Widget mode" hint="Compact metrics card or live TURZX theme preview">
        <Select w={180} aria-label="Widget mode" data={[{ value: 'compact', label: 'Compact' }, { value: 'theme', label: 'Theme preview' }]}
          value={draft.widget.mode || 'compact'} allowDeselect={false} disabled={draft.saving}
          onChange={value => { if (value) draft.setWidget({ mode: value }); }} />
      </Row>
    </Card>
    <Card component="section" aria-label="Notification settings" withBorder padding="md">
      <Title order={4} mb="sm">Notifications</Title>
      <Row title="Enable notifications" hint="Send Windows alerts for limits, resets, cost, and offline nodes">
        <SwitchButton role="switch" label="Enable notifications" checked={draft.notifications.enabled ? 'true' : 'false'} disabled={draft.saving}
          onClick={() => draft.setNotifications({ enabled: !draft.notifications.enabled })} />
      </Row>
      <Row title="Notification sound" hint="Play a sound with usage alerts">
        <SwitchButton role="switch" label="Notification sound" checked={draft.notifications.soundEnabled ? 'true' : 'false'} disabled={draft.saving}
          onClick={() => draft.setNotifications({ soundEnabled: !draft.notifications.soundEnabled })} />
      </Row>
      <Row title="Warning threshold" hint="Notify when remaining quota falls to or below this percent">
        <NumberInput w={110} aria-label="Warning threshold" suffix=" %" min={1} max={99} step={1} allowDecimal={false} clampBehavior="none" hideControls disabled={draft.saving}
          styles={{ input: { textAlign: 'right' } }} value={warnText} onChange={setWarnText}
          onBlur={e => commitWarn(e.currentTarget.value)} onKeyDown={e => { if (e.key === 'Enter') commitWarn(e.currentTarget.value); }} />
      </Row>
      <Row title="Critical threshold" hint="Send urgent alert when remaining quota falls to or below this percent">
        <NumberInput w={110} aria-label="Critical threshold" suffix=" %" min={1} max={99} step={1} allowDecimal={false} clampBehavior="none" hideControls disabled={draft.saving}
          styles={{ input: { textAlign: 'right' } }} value={critText} onChange={setCritText}
          onBlur={e => commitCrit(e.currentTarget.value)} onKeyDown={e => { if (e.key === 'Enter') commitCrit(e.currentTarget.value); }} />
      </Row>
      <Row title="Notify on 100% reset" hint="Notify when a depleted usage limit resets back to 100%">
        <SwitchButton role="switch" label="Notify on 100% reset" checked={draft.notifications.notifyReset ? 'true' : 'false'} disabled={draft.saving}
          onClick={() => draft.setNotifications({ notifyReset: !draft.notifications.notifyReset })} />
      </Row>
      <Row title="Daily cost limit" hint="Alert when today's estimated cost reaches this USD amount (0 disables)">
        <NumberInput w={110} aria-label="Daily cost limit" prefix="$" min={0} step={1} decimalScale={2} clampBehavior="none" hideControls disabled={draft.saving}
          styles={{ input: { textAlign: 'right' } }} value={costText} onChange={setCostText}
          onBlur={e => commitCost(e.currentTarget.value)} onKeyDown={e => { if (e.key === 'Enter') commitCost(e.currentTarget.value); }} />
      </Row>
      <Row title="Node offline alert" hint="Alert when a reporting node goes silent for this many minutes (0 disables)">
        <NumberInput w={110} aria-label="Node offline alert" suffix=" min" min={0} max={1440} step={1} allowDecimal={false} clampBehavior="none" hideControls disabled={draft.saving}
          styles={{ input: { textAlign: 'right' } }} value={offlineText} onChange={setOfflineText}
          onBlur={e => commitOffline(e.currentTarget.value)} onKeyDown={e => { if (e.key === 'Enter') commitOffline(e.currentTarget.value); }} />
      </Row>
      <Divider my="sm" />
      <Group justify="space-between" mb="xs">
        <Text size="sm" fw={600}>Recent alerts ({alerts.length})</Text>
        <Button size="xs" variant="subtle" disabled={alerts.length === 0 || clearNotifications.isPending}
          onClick={() => clearNotifications.mutate()}>Clear</Button>
      </Group>
      {alerts.length === 0 ? (
        <Text size="xs" c="dimmed">No alerts have been triggered.</Text>
      ) : (
        <Stack gap="xs" aria-label="Alert history">
          {alerts.slice(0, 10).map(ev => (
            <Alert key={ev.id} py="xs" color={ev.severity === 'critical' ? 'red' : ev.severity === 'warn' ? 'yellow' : 'teal'} title={ev.title}>
              <Text size="xs">{ev.body}</Text>
            </Alert>
          ))}
        </Stack>
      )}
    </Card>
    <ErrorNotice error={draft.errorFor('display')} />
  </Stack>;
}

export function StyleError() {
  const draft = useSettingsDraft();
  const settings = useQuery(getSettings());
  return draft ? <ErrorNotice error={draft.errorFor('display') ?? settings.error} /> : null;
}

export function DisplaySettings() {
  const draft = useSettingsDraft();
  if (!draft) return null;
  const displays = draft.saved.displays ?? [];
  const options = [
    { value: automatic, label: 'Automatic' },
    ...displays.map(d => ({ value: d.deviceID, label: d.connected ? d.name : `${d.name} (Disconnected)` })),
  ];
  return <Stack gap={4} align="flex-end">
    <Group wrap="wrap" gap="sm" maw="100%">
      <Title order={5}>Output</Title>
      <Select w={280} maw="100%" disabled={draft.saving} aria-label="Output device" data={options} value={draft.display} allowDeselect={false} error={draft.fields.displayID}
        onChange={value => { if (value) draft.setDisplay(value); }} />
    </Group>
    {displays.length === 0 && <Text size="xs" c="dimmed">No TURZX display is connected.</Text>}
  </Stack>;
}
