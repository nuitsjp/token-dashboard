import { useEffect } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Badge, Card, Group, Progress, Stack, Text } from '@mantine/core';
import { analyticsKey, getAnalytics, subscribeAnalytics } from '../../features/analytics/queries';
import { getPreview, previewKey, subscribePreview } from '../../features/display/queries';
import { getSettings } from '../../features/settings/queries';

function compact(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}K`;
  return String(Math.round(n));
}

export function DesktopWidget() {
  const queryClient = useQueryClient();
  const { data: settings } = useQuery(getSettings());
  const { data } = useQuery(getAnalytics());
  const mode = settings?.widget?.mode ?? 'compact';
  const { data: preview } = useQuery({ ...getPreview(), enabled: mode === 'theme' });

  useEffect(() => {
    const offA = subscribeAnalytics(() => void queryClient.invalidateQueries({ queryKey: analyticsKey }));
    const offD = subscribePreview(() => void queryClient.invalidateQueries({ queryKey: previewKey }));
    return () => {
      offA();
      offD();
    };
  }, [queryClient]);

  if (mode === 'theme') {
    return <Card withBorder padding="xs" aria-label="Desktop widget" style={{ background: 'rgba(15, 23, 42, 0.92)' }}>
      <Group justify="space-between" mb={4} style={{ ['--wails-draggable' as string]: 'drag' }}>
        <Text size="xs" fw={600}>Token Dashboard</Text>
        <Badge size="xs" variant="light">Theme</Badge>
      </Group>
      {preview ? (
        <img src={preview} alt="Desktop widget theme preview" style={{ width: '100%', height: 'auto', display: 'block', borderRadius: 4 }} />
      ) : (
        <Text size="xs" c="dimmed">Waiting for preview...</Text>
      )}
    </Card>;
  }

  const tray = data?.tray;
  const burn = data?.details?.burnRate;
  const severityColor = tray?.severity === 'critical' ? 'red' : tray?.severity === 'warn' ? 'yellow' : tray?.severity === 'ok' ? 'green' : 'gray';

  return <Card withBorder padding="sm" aria-label="Desktop widget" style={{ background: 'rgba(15, 23, 42, 0.92)' }}>
    <Stack gap={6}>
      <Group justify="space-between" style={{ ['--wails-draggable' as string]: 'drag' }}>
        <Text size="xs" fw={700} c="dimmed">TOKEN DASHBOARD</Text>
        <Badge size="xs" color={severityColor}>{tray?.ready ? `${tray.onlineNodes}/${tray.totalNodes} nodes` : 'waiting'}</Badge>
      </Group>
      {!tray?.ready ? (
        <Text size="xs" c="dimmed">Waiting for usage data...</Text>
      ) : (
        <>
          <Group justify="space-between" align="baseline">
            <Text size="xl" fw={800}>${tray.todayCostUsd.toFixed(2)}</Text>
            <Text size="xs" c="dimmed">{compact(tray.todayTokens)} today · {burn ? `${compact(burn.tokensPerMin)}/m` : '0/m'}</Text>
          </Group>
          {tray.worstLimitRemaining != null && (
            <div>
              <Group justify="space-between" mb={2}>
                <Text size="xs">{tray.worstLimitLabel}</Text>
                <Text size="xs" fw={700}>{Math.round(tray.worstLimitRemaining)}%</Text>
              </Group>
              <Progress value={tray.worstLimitRemaining} color={severityColor} size="sm" />
            </div>
          )}
        </>
      )}
    </Stack>
  </Card>;
}
