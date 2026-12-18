import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Group, Stack, Text, Title } from '@mantine/core';
import { appInfo } from '../../features/application/queries';
import { SwitchButton } from '../../shared/SwitchButton';
import { getSettings } from '../../features/settings/queries';
import { ErrorNotice } from '../../shared/ErrorNotice';
import { AddStyle } from '../add-style/AddStyle';
import { StyleList } from '../browse-styles/StyleList';
import { UsagePreview } from '../show-usage/UsagePreview';
import { UsageLimitSelect } from '../show-usage/UsageLimitSelect';
import { DeviceOptions, PresentationNotice, ServiceContent } from '../show-usage/ServiceContent';
import { DisplaySettings, DisplayInterval } from './ConfigureHub';
import { automatic, useSettingsDraft } from './SettingsDraft';
import './DisplayEditor.css';

const paths = [
  'M3 4h18v13H3zM12 17v4M8 21h8',
  'M12 3 3 8l9 5 9-5zM3 12l9 5 9-5M3 16l9 5 9-5',
  'M4 5h16M4 12h16M4 19h16',
  'M12 3 4 6v6q1 6 8 9 7-3 8-9V6zM9 12l2 2 4-5',
];
function icon(i: number) {
  return (
    <svg
      aria-hidden
      width="19"
      height="19"
      viewBox="0 0 24 24"
      stroke="currentColor"
      strokeWidth="1.8"
      strokeLinecap="round"
      strokeLinejoin="round"
      fill="none"
    >
      <path d={paths[i]} />
    </svg>
  );
}
const groups = ['Device', 'Style', 'Content', 'Screen protection'];

function ScreenProtection() {
  const [enabled, setEnabled] = useState(() => sessionStorage.getItem('mock-screen-protection') !== 'off');
  return <Group gap="xs" title="Turn off the display after inactivity">
    <Text size="sm" fw={600}>Screen protection</Text>
    <SwitchButton role="switch" label="Screen protection" checked={enabled ? 'true' : 'false'} disabled={false}
      onClick={() => {
        sessionStorage.setItem('mock-screen-protection', enabled ? 'off' : 'on');
        setEnabled(!enabled);
      }} />
    <DisplayInterval field="awayMinutes" protection={enabled} />
  </Group>;
}

export function DisplayEditor() {
  const draft = useSettingsDraft();
  const info = useQuery(appInfo());
  const [tab, setTab] = useState('Style');
  const settings = useQuery({
    ...getSettings(),
    enabled: !!draft && !draft.saving,
    refetchInterval: 2000,
    retry: false,
  });
  if (!draft) return null;
  const devices = draft.saved.displays ?? [];
  const device =
    draft.display === automatic
      ? devices.find((d) => d.connected)
      : devices.find((d) => d.deviceID === draft.display);
  const output = device?.name ?? (draft.display === automatic ? 'Automatic' : draft.display);
  const style = draft.saved.themes?.find((t) => t.id === draft.style)?.name ?? draft.style;
  const interval = <DisplayInterval field={draft.serviceLayout ? 'serviceCycleSeconds' : 'cycleSeconds'} />;
  const content = <>
    <ServiceContent expanded={info.data?.uiMock} />
    {info.data?.uiMock ? <Group className="interval" justify="space-between">{interval}</Group> : interval}
    <UsageLimitSelect />
  </>;
  if (info.data?.uiMock) return (
    <div className="usb overview">
      <Group justify="space-between" mb="md">
        <Title order={2}>USB Display</Title>
        <Group gap="lg" maw="100%">
          <ScreenProtection />
          <DisplaySettings connected={!!device?.connected} />
        </Group>
      </Group>
      <PresentationNotice />
      <ErrorNotice error={draft.errorFor('display') ?? settings.error} />
      <UsagePreview title="Preview" control={<>
        <Text size="sm" c="dimmed" ml="auto">{style}</Text>
        <DeviceOptions />
      </>} />
      <div className="columns">
        <section className="editor" aria-label="Style">
          <Stack gap="md">
            <AddStyle heading={<Title order={3} size="h4">Style</Title>} />
            <StyleList disabled={settings.isError} />
          </Stack>
        </section>
        <section className="editor" aria-label="Content">
          <Stack gap="md">
            <Group mih={36}><Title order={3} size="h4">Content</Title></Group>
            {content}
          </Stack>
        </section>
      </div>
    </div>
  );
  const summaries = [
    output,
    style,
    draft.serviceLayout
      ? 'Page interval · ' + draft.serviceCycleSeconds + ' s'
      : draft.cycle
        ? 'Cycle · ' + draft.cycleSeconds + ' s'
        : 'Cycle off',
    'Away · ' + draft.awayMinutes + ' min',
  ];
  const heading = (
    <Title order={3} size="h4">
      {tab}
    </Title>
  );
  return (
    <div className="usb">
      <Group justify="space-between" mb="md">
        <Title order={2}>USB Display</Title>
        <Group gap="sm">
          <Text size="xs" c={device?.connected ? 'teal.3' : 'dimmed'}>
            {device?.connected ? '● Connected' : 'Disconnected'}
          </Text>
          <Text size="sm" fw={600}>
            {output}
          </Text>
        </Group>
      </Group>
      <PresentationNotice />
      <div className="columns">
        <div className="left">
          <UsagePreview
            title="Preview"
            control={
              <Text size="sm" c="dimmed" ml="auto">
                {style}
              </Text>
            }
          />
          <section className="categories">
            <Title order={3} size="h4" mb="sm">
              Display settings
            </Title>
            {groups.map((name, i) => (
              <button
                key={name}
                className="category"
                aria-label={name}
                aria-pressed={tab === name}
                onClick={() => setTab(name)}
              >
                {icon(i)}
                {name}
                <span title={summaries[i]}>{summaries[i]}</span>›
              </button>
            ))}
          </section>
        </div>
        <section className="editor" aria-label={tab}>
          <Stack gap="md">
            {tab === 'Style' ? <AddStyle heading={heading} /> : heading}
            <ErrorNotice error={draft.errorFor('display') ?? settings.error} />
            {tab === 'Device' && (
              <>
                <DisplaySettings />
                <DeviceOptions />
              </>
            )}
            {tab === 'Style' && <StyleList disabled={settings.isError} />}
            {tab === 'Content' && content}
            {tab === 'Screen protection' && <DisplayInterval field="awayMinutes" />}
          </Stack>
        </section>
      </div>
    </div>
  );
}
