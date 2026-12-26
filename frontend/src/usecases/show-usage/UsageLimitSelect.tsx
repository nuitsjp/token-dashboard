import { useEffect } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Stack, Text, Title } from '@mantine/core';
import { getLimits, limitsKey, useSetShown } from '../../features/display/queries';
import { UsageLimitCards } from './UsageLimitCards';
import { ErrorNotice } from '../../shared/ErrorNotice';
import { useSettingsDraft } from '../configure-hub/SettingsDraft';
import { subscribeUsage } from '../../features/analytics/queries';

export function UsageLimitSelect() {
  const hint = useSettingsDraft()?.displayOffHint;
  const client = useQueryClient();
  const limits = useQuery({ ...getLimits(), enabled: !hint });
  const setShown = useSetShown();
  useEffect(() => {
    if (hint) return;
    return subscribeUsage(() => void client.invalidateQueries({ queryKey: limitsKey }));
  }, [client, hint]);
  const contracts = limits.data ?? [];
  return <Stack gap="md">
    <div>
      <Title order={2}>Usage Limits</Title>
      <Text size="sm" c="dimmed">Choose which limits to show on both the USB display and the desktop widget.</Text>
    </div>
    <ErrorNotice error={limits.error ?? setShown.error} />
    {hint ? <Text size="sm" c="dimmed">Display is off on this PC. {hint}</Text>
      : contracts.length === 0
      ? !limits.error && <Text size="sm" c="dimmed">Waiting for usage.</Text>
      : <UsageLimitCards contracts={contracts} disabled={setShown.isPending} onShown={setShown.mutate} />}
  </Stack>;
}
