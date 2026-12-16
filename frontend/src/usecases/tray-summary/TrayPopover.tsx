import { useEffect } from 'react';
import { Link } from '@tanstack/react-router';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Badge, Button, Card, Divider, Group, Progress, Stack, Text, Title } from '@mantine/core';
import { analyticsKey, getAnalytics, subscribeAnalytics } from '../../features/analytics/queries';
import { useSettingsDraft } from '../configure-hub/SettingsDraft';

function compact(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}K`;
  return String(Math.round(n));
}

export function TrayPopover() {
  const hint = useSettingsDraft()?.displayOffHint;
  const queryClient = useQueryClient();
  const { data } = useQuery(getAnalytics());

  useEffect(() => subscribeAnalytics(() => void queryClient.invalidateQueries({ queryKey: analyticsKey })), [queryClient]);

  const tray = hint ? undefined : data?.tray;
  const limits = data?.limits?.providers ?? [];
  const severityColor = tray?.severity === 'critical' ? 'red' : tray?.severity === 'warn' ? 'yellow' : tray?.severity === 'ok' ? 'green' : 'gray';

  return <Card withBorder padding="md" m="xs" aria-label="Tray quick summary">
    <Stack gap="sm">
      <Group justify="space-between">
        <Title order={5}>Token Dashboard</Title>
        <Badge color={severityColor}>{hint ? 'Display off' : tray?.severity ?? 'unknown'}</Badge>
      </Group>
      {!tray?.ready ? (
        <Text size="sm" c="dimmed">{hint ?? 'Waiting for usage data...'}</Text>
      ) : (
        <>
          <Group justify="space-between">
            <div>
              <Text size="xs" c="dimmed">Today</Text>
              <Text fw={700} size="lg">${tray.todayCostUsd.toFixed(2)}</Text>
              <Text size="xs" c="dimmed">{compact(tray.todayTokens)} tokens</Text>
            </div>
            <div style={{ textAlign: 'right' }}>
              <Text size="xs" c="dimmed">Month</Text>
              <Text fw={600}>${tray.monthCostUsd.toFixed(2)}</Text>
              <Text size="xs" c="dimmed">Nodes {tray.onlineNodes}/{tray.totalNodes}</Text>
            </div>
          </Group>
          {tray.worstLimitRemaining != null && (
            <div>
              <Group justify="space-between" mb={4}>
                <Text size="xs" fw={600}>{tray.worstLimitLabel}</Text>
                <Text size="xs" fw={700}>{Math.round(tray.worstLimitRemaining)}% left</Text>
              </Group>
              <Progress value={tray.worstLimitRemaining} color={severityColor} size="md" />
            </div>
          )}
          <Text size="xs" c="dimmed" aria-label="Tray tooltip">{tray.tooltip}</Text>
          {limits.length > 0 && (
            <>
              <Divider />
              <Stack gap={6}>
                {limits.slice(0, 4).flatMap(p =>
                  (p.windows ?? []).filter(w => w.showMeter).slice(0, 2).map((w, idx) => {
                    const rem = w.remainingPercent ?? (w.usedPercent != null ? 100 - w.usedPercent : 0);
                    return (
                      <Group key={`${p.provider}-${w.label}-${idx}`} justify="space-between">
                        <Text size="xs">{p.provider} {w.label}</Text>
                        <Text size="xs" fw={600}>{Math.round(rem)}%</Text>
                      </Group>
                    );
                  }),
                )}
              </Stack>
            </>
          )}
        </>
      )}
      <Divider />
      <Group justify="space-between">
        <Text size="xs" c="dimmed">Alerts: {data?.notifications?.length ?? 0}</Text>
        <Button component={Link} to="/dashboard" size="xs" variant="light">Open Dashboard</Button>
      </Group>
    </Stack>
  </Card>;
}
