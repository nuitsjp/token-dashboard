import { useQuery } from '@tanstack/react-query';
import { Group, Stack, Text, Title } from '@mantine/core';
import { SwitchButton } from '../../shared/SwitchButton';
import { getSettings } from '../../features/settings/queries';
import { ErrorNotice } from '../../shared/ErrorNotice';
import { AddStyle } from '../add-style/AddStyle';
import { StyleList } from '../browse-styles/StyleList';
import { UsagePreview } from '../show-usage/UsagePreview';
import { DeviceOptions, PresentationNotice, ServiceContent } from '../show-usage/ServiceContent';
import { DisplaySettings, DisplayInterval } from './ConfigureHub';
import { automatic, useSettingsDraft } from './SettingsDraft';
import './DisplayEditor.css';

export function DisplayEditor() {
  const draft = useSettingsDraft();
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
  const style = draft.saved.themes?.find((t) => t.id === draft.style)?.name ?? draft.style;
  const interval = <DisplayInterval field={draft.serviceLayout ? 'serviceCycleSeconds' : 'cycleSeconds'} />;
  const content = <>
    <ServiceContent />
    <Group className="interval" justify="space-between">{interval}</Group>
  </>;
  return (
    <div className="usb">
      <Group justify="space-between" mb="md">
        <Title order={2}>USB Display</Title>
        <Group gap="lg" maw="100%">
          <Group gap="xs" title="Turn off the display after inactivity">
            <Text size="sm" fw={600}>Screen protection</Text>
            <SwitchButton role="switch" label="Screen protection" checked={draft.screenProtection ? 'true' : 'false'}
              disabled={draft.saving} onClick={() => draft.setScreenProtection(!draft.screenProtection)} />
            <DisplayInterval field="awayMinutes" />
          </Group>
          <DisplaySettings connected={!!device?.connected} />
        </Group>
      </Group>
      {draft.displayOffHint && <Text size="sm" c="dimmed">Display is off on this PC. {draft.displayOffHint}</Text>}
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
}
