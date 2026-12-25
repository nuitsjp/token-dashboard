import { Divider, Stack, Text, Title } from '@mantine/core';
import { useQuery } from '@tanstack/react-query';
import { getWidget } from '../../features/analytics/queries';
import { useSetWidgetLimitsShown } from '../../features/settings/queries';
import { ErrorNotice } from '../../shared/ErrorNotice';
import { UsageLimitCards } from '../show-usage/UsageLimitCards';
import { useSettingsDraft } from '../configure-hub/SettingsDraft';

export function WidgetLimits() {
  const hint = useSettingsDraft()?.displayOffHint;
  const widget = useQuery({ ...getWidget(), enabled: !hint });
  const save = useSetWidgetLimitsShown();
  const contracts = widget.data?.contracts;
  const message = hint || widget.data?.limitsError;
  return (
    <Stack component="section" aria-label="Widget usage limits" gap="sm" px="md" pb="md">
      <Divider mb="xs" />
      <div>
        <Title order={4}>Desktop widget</Title>
        <Text size="sm" c="dimmed">Choose which limits appear in the widget. USB Display settings are separate.</Text>
      </div>
      <Title order={5}>Usage Limits</Title>
      <ErrorNotice error={widget.error ?? save.error} />
      {message ? <Text size="sm">{message}</Text> : contracts?.length ? (
        <UsageLimitCards contracts={contracts} serviceLayout={false} onShown={save.mutate} disabled={save.isPending} />
      ) : !widget.error && <Text size="sm" c="dimmed">Waiting for usage.</Text>}
    </Stack>
  );
}
