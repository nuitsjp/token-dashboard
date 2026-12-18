import type { ReactNode } from 'react';
import { useEffect, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Alert, Button, Card, Divider, Group, NumberInput, Select, Stack, Text, Title } from '@mantine/core';
import { SwitchButton } from '../../shared/SwitchButton';
import { ErrorNotice } from '../../shared/ErrorNotice';
import { automatic, useSettingsDraft } from './SettingsDraft';
import { BackgroundOperation } from './BackgroundOperation';
import { getSettings } from '../../features/settings/queries';
import { analyticsKey, getAnalytics, subscribeAnalytics, useClearNotifications } from '../../features/analytics/queries';
import styles from './ConfigureHub.module.css';

export { ConnectionCanvas as ConnectionSettings } from './ConnectionCanvas';

function Row({ title, hint, children }: { title: ReactNode; hint?: string; children: ReactNode }) {
  return <div className={styles.row}>
    <div><Text component="div" fw={600}>{title}</Text>{hint && <Text size="xs" c="dimmed">{hint}</Text>}</div>
    <div>{children}</div>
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
    <BackgroundOperation />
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
