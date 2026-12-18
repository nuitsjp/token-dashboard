import { useEffect } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Card, Text, Title } from '@mantine/core';
import { getLimits, limitsKey, subscribePreview, useSetShown } from '../../features/display/queries';
import { UsageLimitCards } from './UsageLimitCards';
import { ErrorNotice } from '../../shared/ErrorNotice';
import styles from './UsageLimitSelect.module.css';
import { useSettingsDraft } from '../configure-hub/SettingsDraft';

// Chooses which contracts and windows are drawn. A choice applies at once, so the preview above shows
// the result. A contract is on when all its windows are, and its switch changes all of them.
export function UsageLimitSelect() {
  const draft = useSettingsDraft();
  const serviceLayout = draft?.serviceLayout ?? false;
  const client = useQueryClient();
  const limits = useQuery(getLimits());
  const setShown = useSetShown();
  useEffect(() => subscribePreview(() => void client.invalidateQueries({ queryKey: limitsKey })), [client]);
  const contracts = limits.data ?? [];
  return <Card withBorder padding="md" className={styles.panel} data-service-layout={serviceLayout}>
    <Title order={4} mb="sm">Usage Limits</Title>
    <ErrorNotice error={limits.error ?? setShown.error} />
    {draft?.displayOffHint ? <Text size="sm" c="dimmed">Display is off on this PC. {draft.displayOffHint}</Text>
      : contracts.length === 0
      ? !limits.error && <Text size="sm" c="dimmed">Waiting for usage.</Text>
      : <div className={styles.scroll}><UsageLimitCards contracts={contracts} serviceLayout={serviceLayout} onShown={setShown.mutate} /></div>}
  </Card>;
}
