import type { ReactNode } from 'react';
import { useEffect, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Alert, Button, Card, Divider, Group, NumberInput, Select, Stack, Text, Title } from '@mantine/core';
import { SwitchButton } from '../../shared/SwitchButton';
import { ErrorNotice } from '../../shared/ErrorNotice';
import { automatic, useSettingsDraft } from './SettingsDraft';
import { appInfo } from '../../features/application/queries';
import { analyticsKey, getAnalytics, subscribeAnalytics, useClearNotifications } from '../../features/analytics/queries';
import styles from './ConfigureHub.module.css';

export { ConnectionCanvas as ConnectionSettings } from './ConnectionCanvas';

function Row({ title, hint, children }: { title: ReactNode; hint?: string; children: ReactNode }) {
  return <div className={styles.row}>
    <div><Text component="div" fw={600}>{title}</Text>{hint && <Text size="xs" c="dimmed">{hint}</Text>}</div>
    <div>{children}</div>
  </div>;
}

export function WidgetSettings() {
  const draft = useSettingsDraft();
  const info = useQuery(appInfo());
  if (!draft) return null;
  return <Stack>
    <Card component="section" aria-label="Desktop widget settings" withBorder padding="md">
      <Row title="Show desktop widget" hint="Keep an always-on-top mini overlay on the Windows desktop">
        <SwitchButton role="switch" label="Show desktop widget" checked={draft.widget.enabled ? 'true' : 'false'} disabled={draft.saving}
          onClick={() => draft.setWidget({ enabled: !draft.widget.enabled })} />
      </Row>
      {info.data && !info.data.uiMock && <Row title="Widget mode" hint="Compact metrics card or live TURZX theme preview">
        <Select w={180} aria-label="Widget mode" data={[{ value: 'compact', label: 'Compact' }, { value: 'theme', label: 'Theme preview' }]}
          value={draft.widget.mode || 'compact'} allowDeselect={false} disabled={draft.saving}
          onChange={value => { if (value) draft.setWidget({ mode: value }); }} />
      </Row>}
    </Card>
    <ErrorNotice error={draft.errorFor('display')} />
  </Stack>;
}

export function DisplayInterval({ field, protection }: { field: 'cycleSeconds' | 'serviceCycleSeconds' | 'awayMinutes'; protection?: boolean }) {
  const draft = useSettingsDraft();
  const [text, setText] = useState<number | string>('');
  const value = draft?.[field];
  const saving = draft?.saving;
  useEffect(() => { if (!saving && value !== undefined) setText(value); }, [field, value, saving]);
  if (!draft) return null;
  const away = field === 'awayMinutes';
  const cycle = field === 'cycleSeconds';
  const label = away ? 'Away time' : cycle ? 'Cycle time' : 'Page interval';
  const min = away ? 1 : 5;
  const max = away ? 240 : 3600;
  const disabled = draft.saving || (cycle && !draft.cycle) || protection === false;
  const save = away ? draft.setAwayMinutes : cycle ? draft.setCycleSeconds : draft.setServiceCycleSeconds;
  function commit(raw: string) {
    const input = raw.replace(/\s*(min|s)$/, '').trim();
    const number = /^\d+$/.test(input) ? Number(input) : NaN;
    if (!disabled && number >= min && number <= max && number !== value) save(number);
    else setText(value!);
  }
  return <>
    {cycle && <Group justify="space-between">
      <Text fw={600}>Cycle</Text>
      <SwitchButton role="switch" label="Cycle" checked={draft.cycle ? 'true' : 'false'} disabled={draft.saving} onClick={() => draft.setCycle(!draft.cycle)} />
    </Group>}
    <Group justify="space-between">
      {protection === undefined && <Text fw={600} c={disabled ? 'dimmed' : undefined}>{label}</Text>}
      <NumberInput w={protection === undefined ? 110 : 90} aria-label={label} suffix={away ? ' min' : ' s'} min={min} max={max} step={1}
        clampBehavior="none" hideControls disabled={disabled}
        styles={{ input: { textAlign: 'right' } }} error={draft.fields[field]}
        value={text} onChange={setText} onBlur={e => commit(e.currentTarget.value)}
        onKeyDown={e => { if (e.key === 'Enter') e.currentTarget.blur(); }} />
    </Group>
    {away && protection === undefined && <Text size="sm" c="dimmed">Turn off the display after inactivity. Applies to all displays.</Text>}
    {field === 'serviceCycleSeconds' && <ErrorNotice error={draft.errorFor('service-interval')} />}
  </>;
}

export function NotificationSettings() {
  const draft = useSettingsDraft();
  const queryClient = useQueryClient();
  const analytics = useQuery(getAnalytics());
  const clearNotifications = useClearNotifications();

  const [warnText, setWarnText] = useState<number | string>(20);
  const [critText, setCritText] = useState<number | string>(5);
  const [costText, setCostText] = useState<number | string>(0);
  const [offlineText, setOfflineText] = useState<number | string>(10);

  const saving = draft?.saving;
  const notif = draft?.notifications;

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
    <Card component="section" aria-label="Notification settings" withBorder padding="md">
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

export function DisplaySettings({ connected }: { connected?: boolean }) {
  const draft = useSettingsDraft();
  if (!draft) return null;
  const displays = draft.saved.displays ?? [];
  const options = [
    { value: automatic, label: 'Automatic' },
    ...displays.map(d => ({ value: d.deviceID, label: d.connected || connected !== undefined ? d.name : `${d.name} (Disconnected)` })),
  ];
  const select = <Select w={connected === undefined ? 280 : 302} maw="100%" disabled={draft.saving} aria-label="Output device"
    leftSection={connected === undefined ? undefined : <Text size="xs" c={connected ? 'teal.3' : 'dimmed'}>● {connected ? 'Connected' : 'Disconnected'}</Text>}
    renderOption={connected === undefined ? undefined : ({ option }) => {
      const device = displays.find(d => d.deviceID === option.value);
      return <>{option.label}{device && !device.connected && ' (Disconnected)'}</>;
    }}
    leftSectionWidth={connected === undefined ? undefined : 108} leftSectionPointerEvents="none"
    data={options} value={draft.display} allowDeselect={false} error={draft.fields.displayID}
    onChange={value => { if (value) draft.setDisplay(value); }} />;
  if (connected !== undefined) return select;
  return <Stack gap={4} align="stretch">
    <Group wrap="wrap" justify="space-between" gap="sm" maw="100%">
      <Title order={5}>Output</Title>
      {select}
    </Group>
    {displays.length === 0 && <Text size="xs" c="dimmed">No TURZX display is connected.</Text>}
  </Stack>;
}
