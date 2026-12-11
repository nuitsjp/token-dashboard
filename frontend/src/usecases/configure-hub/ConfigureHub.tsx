import type { ReactNode } from 'react';
import { useEffect, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Alert, Badge, Button, Card, Divider, Group, NumberInput, PasswordInput, Select, Stack, Text, TextInput, Title } from '@mantine/core';
import { SwitchButton } from '../../shared/SwitchButton';
import { ErrorNotice } from '../../shared/ErrorNotice';
import { automatic, useSettingsDraft } from './SettingsDraft';
import { getSettings } from '../../features/settings/queries';
import { analyticsKey, getAnalytics, subscribeAnalytics, useClearNotifications } from '../../features/analytics/queries';
import styles from './ConfigureHub.module.css';

function Row({ title, hint, children }: { title: ReactNode; hint?: string; children: ReactNode }) {
  return <div className={styles.row}>
    <div><Text component="div" fw={600}>{title}</Text>{hint && <Text size="xs" c="dimmed">{hint}</Text>}</div>
    <div>{children}</div>
  </div>;
}

function TokenLabel({ label, isSet }: { label: string; isSet: boolean }) {
  return <Group gap="xs" component="span">
    {label}
    <Badge size="sm" variant="light" color={isSet ? 'green' : 'gray'}>{isSet ? 'Set' : 'Not set'}</Badge>
  </Group>;
}

function SaveBar() {
  const draft = useSettingsDraft();
  if (!draft) return null;
  return <>
    <ErrorNotice error={draft.errorFor('connection')} />
    {draft.done && !draft.connectionDirty && <Alert color="green" py="xs" mt="sm">Saved.</Alert>}
    <Group justify="flex-end" mt="md" pt="md" className={styles.bar}>
      <Button loading={draft.saving} onClick={draft.submitConnection}>Save</Button>
    </Group>
  </>;
}

export function ConnectionSettings() {
  const draft = useSettingsDraft();
  if (!draft) return null;
  const { fields, saved } = draft;
  return <Card withBorder padding="md">
    <Title order={4} mb="sm">Usage source</Title>
    <Row title="Data source" hint="Where display usage is read from">
      <Select aria-label="Data source" data={['Local', 'Hub']} value={draft.source} allowDeselect={false} error={fields.source}
        onChange={value => { if (value) draft.setSource(value); }} />
    </Row>
    {draft.source === 'Hub' && <>
      <Title order={4} mt="lg" mb="sm">Hub connection</Title>
      <Row title="Hub URL" hint="Where to connect">
        <TextInput aria-label="Hub URL" placeholder="https://hub.example.com" value={draft.url} error={fields.url}
          onChange={e => draft.setURL(e.currentTarget.value)} />
      </Row>
      <Row title={<TokenLabel label="Access token" isSet={saved.tokenSet} />}
        hint={saved.tokenSet ? 'Leave blank to keep the saved token.' : undefined}>
        <PasswordInput aria-label="Access token" value={draft.token} error={fields.token} autoComplete="off"
          onChange={e => draft.setToken(e.currentTarget.value)} />
      </Row>
    </>}

    <Divider my="lg" />
    <Title order={4} mb="sm">Node &amp; Sync Roles</Title>
    <Row title="Local collector" hint="Collect local tokscale usage independently of the display source">
      <SwitchButton role="switch" label="Local collector" checked={draft.collectorEnabled ? 'true' : 'false'} disabled={draft.saving}
        onClick={() => draft.setCollectorEnabled(!draft.collectorEnabled)} />
    </Row>
    {draft.collectorEnabled && <>
      <Row title="Collect usage limits" hint="Poll provider quota windows from this machine">
        <SwitchButton role="switch" label="Collect usage limits" checked={draft.collectLimits ? 'true' : 'false'} disabled={draft.saving}
          onClick={() => draft.setCollectLimits(!draft.collectLimits)} />
      </Row>
      <Row title="Node ID" hint="Unique lowercase identifier for this machine">
        <TextInput aria-label="Node ID" value={draft.nodeId} error={fields['roles.nodeId']}
          onChange={e => draft.setNodeId(e.currentTarget.value)} />
      </Row>
      <Row title="Node name" hint="Optional display name shown on Dashboard">
        <TextInput aria-label="Node name" placeholder="Home Windows A" value={draft.nodeName}
          onChange={e => draft.setNodeName(e.currentTarget.value)} />
      </Row>
    </>}

    <Row title="Built-in Hub" hint="Accept Push data from subordinate nodes and stream via SSE">
      <SwitchButton role="switch" label="Built-in Hub" checked={draft.hubEnabled ? 'true' : 'false'} disabled={draft.saving}
        onClick={() => draft.setHubEnabled(!draft.hubEnabled)} />
    </Row>
    {draft.hubEnabled && <>
      <Row title="Hub ID" hint="Unique identifier added to via path">
        <TextInput aria-label="Hub ID" placeholder="work-hub" value={draft.hubId} error={fields['roles.hubId']}
          onChange={e => draft.setHubId(e.currentTarget.value)} />
      </Row>
      <Row title="Listen address" hint="Host and port for Built-in Hub">
        <TextInput aria-label="Listen address" placeholder="0.0.0.0:17321" value={draft.hubListen} error={fields['roles.hubListen']}
          onChange={e => draft.setHubListen(e.currentTarget.value)} />
      </Row>
      <Row title={<TokenLabel label="Hub ingest token" isSet={saved.roles?.hubIngestTokenSet ?? false} />}
        hint={saved.roles?.hubIngestTokenSet ? 'Leave blank to keep the saved token.' : undefined}>
        <PasswordInput aria-label="Hub ingest token" value={draft.hubIngestToken} error={fields['roles.hubIngestToken']} autoComplete="off"
          onChange={e => draft.setHubIngestToken(e.currentTarget.value)} />
      </Row>
      <Row title={<TokenLabel label="Hub read token" isSet={saved.roles?.hubReadTokenSet ?? false} />}
        hint={saved.roles?.hubReadTokenSet ? 'Leave blank to keep the saved token.' : undefined}>
        <PasswordInput aria-label="Hub read token" value={draft.hubReadToken} error={fields['roles.hubReadToken']} autoComplete="off"
          onChange={e => draft.setHubReadToken(e.currentTarget.value)} />
      </Row>
    </>}

    <Row title="Upstream Link" hint="Forward local or aggregated Hub data to an upstream Hub">
      <SwitchButton role="switch" label="Upstream Link" checked={draft.upstreamEnabled ? 'true' : 'false'} disabled={draft.saving}
        onClick={() => draft.setUpstreamEnabled(!draft.upstreamEnabled)} />
    </Row>
    {draft.upstreamEnabled && <>
      <Row title="Upstream Hub URL" hint="Target upstream Hub base URL">
        <TextInput aria-label="Upstream Hub URL" placeholder="http://100.64.0.1:17321" value={draft.upstreamUrl} error={fields['roles.upstreamUrl']}
          onChange={e => draft.setUpstreamUrl(e.currentTarget.value)} />
      </Row>
      <Row title={<TokenLabel label="Upstream ingest token" isSet={saved.roles?.upstreamTokenSet ?? false} />}
        hint={saved.roles?.upstreamTokenSet ? 'Leave blank to keep the saved token.' : undefined}>
        <PasswordInput aria-label="Upstream ingest token" value={draft.upstreamToken} error={fields['roles.upstreamToken']} autoComplete="off"
          onChange={e => draft.setUpstreamToken(e.currentTarget.value)} />
      </Row>
    </>}

    <SaveBar />
  </Card>;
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
