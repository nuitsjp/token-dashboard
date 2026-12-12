import type { TokenBreakdown } from '@bindings/token-monitor-turzx/internal/usage/models';
import { useEffect, useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Badge, Card, Group, Progress, Select, SimpleGrid, Stack, Table, Text, Title, Tooltip } from '@mantine/core';
import { analyticsKey, getAnalytics, subscribeAnalytics } from '../../features/analytics/queries';

function formatTokens(n: number): string {
  if (n >= 1_000_000_000) return `${(n / 1_000_000_000).toFixed(2)}B`;
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}K`;
  return String(Math.round(n));
}

function formatCost(usd: number): string {
  return `$${usd.toFixed(2)}`;
}

export function totalVisibleTokens(tokens: TokenBreakdown): number {
  return tokens.input + tokens.output + tokens.cacheRead + tokens.cacheWrite + (tokens.unclassified ?? 0);
}

function heatColor(ratio: number): string {
  if (ratio <= 0) return 'rgba(148, 163, 184, 0.14)';
  if (ratio < 0.25) return '#0e4429';
  if (ratio < 0.5) return '#006d32';
  if (ratio < 0.75) return '#26a641';
  return '#39d353';
}

export function UsageDashboard() {
  const queryClient = useQueryClient();
  const { data } = useQuery(getAnalytics());
  const [clientFilter, setClientFilter] = useState<string>('all');

  useEffect(() => subscribeAnalytics(() => void queryClient.invalidateQueries({ queryKey: analyticsKey })), [queryClient]);

  const details = data?.details;
  const daily = useMemo(() => details?.daily ?? [], [details]);
  const clientOptions = useMemo(() => {
    const names = (details?.clients ?? []).map(c => c.client);
    return [{ value: 'all', label: 'All tools' }, ...names.map(name => ({ value: name, label: name }))];
  }, [details]);

  const filteredDaily = useMemo(() => {
    return daily.map(d => {
      if (clientFilter === 'all') {
        return { date: d.date, tokens: totalVisibleTokens(d.tokens), costUsd: d.costUsd };
      }
      const entry = d.clients?.[clientFilter];
      if (!entry) return { date: d.date, tokens: 0, costUsd: 0 };
      return { date: d.date, tokens: totalVisibleTokens(entry.tokens), costUsd: entry.costUsd };
    });
  }, [daily, clientFilter]);

  const maxDayTokens = useMemo(() => Math.max(1, ...filteredDaily.map(d => d.tokens)), [filteredDaily]);

  if (!data?.ready) {
    return <Card withBorder padding="lg">
      <Title order={3}>Dashboard</Title>
      <Text c="dimmed" mt="xs">Waiting for usage data from {data?.source ?? 'Local'}...</Text>
    </Card>;
  }

  const periods = data.periods;
  const tokens = details?.tokens;
  const burn = details?.burnRate;
  const nodes = details?.nodes ?? [];
  const models = details?.models ?? [];
  const limits = data.limits?.providers ?? [];

  return <Stack gap="md">
    <Group justify="space-between" align="center">
      <Group gap="sm">
        <Title order={2}>Dashboard</Title>
        <Badge variant="light" color="blue">{data.source}{details?.hubId ? ` · ${details.hubId}` : ''}</Badge>
      </Group>
      <Select aria-label="Filter by tool" w={200} data={clientOptions} value={clientFilter} allowDeselect={false}
        onChange={v => { if (v) setClientFilter(v); }} />
    </Group>

    <SimpleGrid cols={{ base: 1, sm: 2, lg: 5 }} spacing="md">
      <Card withBorder padding="md" aria-label="Today usage">
        <Text size="xs" c="dimmed" tt="uppercase" fw={600}>Today</Text>
        <Title order={3} mt={4}>{formatCost(periods.today.costUsd)}</Title>
        <Text size="sm" c="dimmed">{formatTokens(periods.today.totalTokens)} tokens</Text>
      </Card>
      <Card withBorder padding="md" aria-label="Month usage">
        <Text size="xs" c="dimmed" tt="uppercase" fw={600}>This Month</Text>
        <Title order={3} mt={4}>{formatCost(periods.month.costUsd)}</Title>
        <Text size="sm" c="dimmed">{formatTokens(periods.month.totalTokens)} tokens</Text>
      </Card>
      <Card withBorder padding="md" aria-label="All-time usage">
        <Text size="xs" c="dimmed" tt="uppercase" fw={600}>All-Time</Text>
        <Title order={3} mt={4}>{formatCost(periods.allTime.costUsd)}</Title>
        <Text size="sm" c="dimmed">{formatTokens(periods.allTime.totalTokens)} tokens</Text>
      </Card>
      <Card withBorder padding="md" aria-label="Burn rate">
        <Text size="xs" c="dimmed" tt="uppercase" fw={600}>Burn Rate</Text>
        <Title order={3} mt={4}>{burn ? `${formatTokens(burn.tokensPerMin)}/min` : '0/min'}</Title>
        <Text size="sm" c="dimmed">{burn ? `${formatCost(burn.costUsdPerHour)}/hr` : '$0.00/hr'}</Text>
      </Card>
      <Card withBorder padding="md" aria-label="Cache and nodes">
        <Text size="xs" c="dimmed" tt="uppercase" fw={600}>Cache &amp; Nodes</Text>
        <Title order={3} mt={4}>{(details?.cacheHitRate ?? 0).toFixed(1)}% cache</Title>
        <Text size="sm" c="dimmed">Nodes online: {details?.onlineNodes ?? 0} / {details?.totalNodes ?? 0}</Text>
      </Card>
    </SimpleGrid>

    <Card withBorder padding="md" aria-label="Activity heatmap">
      <Group justify="space-between" mb="sm">
        <Title order={4}>Activity History ({filteredDaily.length} days)</Title>
        {tokens && (
          <Group gap="xs">
            <Badge variant="outline" size="sm">In {formatTokens(tokens.input)}</Badge>
            <Badge variant="outline" size="sm">Out {formatTokens(tokens.output)}</Badge>
            <Badge variant="outline" size="sm" color="teal">Cache Read {formatTokens(tokens.cacheRead)}</Badge>
            <Badge variant="outline" size="sm" color="grape">Reasoning {formatTokens(tokens.reasoning)}</Badge>
            {!!tokens.unclassified && <Badge variant="outline" size="sm" color="orange">Unclassified {formatTokens(tokens.unclassified)}</Badge>}
          </Group>
        )}
      </Group>
      {filteredDaily.length === 0 ? (
        <Text size="sm" c="dimmed">No daily history recorded yet.</Text>
      ) : (
        <div style={{ display: 'flex', flexWrap: 'wrap', gap: 4 }} role="list" aria-label="Daily activity cells">
          {filteredDaily.map(d => (
            <Tooltip key={d.date} label={`${d.date}: ${formatTokens(d.tokens)} tokens (${formatCost(d.costUsd)})`}>
              <div role="listitem" data-date={d.date} style={{
                width: 16, height: 16, borderRadius: 3,
                backgroundColor: heatColor(d.tokens / maxDayTokens),
              }} />
            </Tooltip>
          ))}
        </div>
      )}
    </Card>

    <Card withBorder padding="md" aria-label="Nodes topology">
      <Title order={4} mb="sm">Nodes &amp; Topology ({nodes.length})</Title>
      {nodes.length === 0 ? (
        <Text size="sm" c="dimmed">No nodes reported.</Text>
      ) : (
        <Table striped highlightOnHover>
          <Table.Thead>
            <Table.Tr>
              <Table.Th>Node</Table.Th>
              <Table.Th>Route (via)</Table.Th>
              <Table.Th>Status</Table.Th>
              <Table.Th style={{ textAlign: 'right' }}>Today</Table.Th>
              <Table.Th style={{ textAlign: 'right' }}>Month</Table.Th>
              <Table.Th style={{ textAlign: 'right' }}>All-Time</Table.Th>
            </Table.Tr>
          </Table.Thead>
          <Table.Tbody>
            {nodes.map(n => (
              <Table.Tr key={n.nodeId}>
                <Table.Td>
                  <Text size="sm" fw={600}>{n.nodeName || n.nodeId}</Text>
                  <Text size="xs" c="dimmed">{n.nodeId}</Text>
                </Table.Td>
                <Table.Td>
                  {n.via && n.via.length > 0 ? (
                    <Group gap={4}>{n.via.map(hop => <Badge key={hop} size="xs" variant="light">{hop}</Badge>)}</Group>
                  ) : (
                    <Text size="xs" c="dimmed">Direct</Text>
                  )}
                </Table.Td>
                <Table.Td>
                  <Badge size="sm" color={n.status === 'online' ? 'green' : n.status === 'stale' ? 'yellow' : 'gray'}>{n.status}</Badge>
                </Table.Td>
                <Table.Td style={{ textAlign: 'right' }}>{formatTokens(n.todayTokens)} ({formatCost(n.todayCostUsd)})</Table.Td>
                <Table.Td style={{ textAlign: 'right' }}>{formatTokens(n.monthTokens)} ({formatCost(n.monthCostUsd)})</Table.Td>
                <Table.Td style={{ textAlign: 'right' }}>{formatTokens(n.allTimeTokens)} ({formatCost(n.allTimeCostUsd)})</Table.Td>
              </Table.Tr>
            ))}
          </Table.Tbody>
        </Table>
      )}
    </Card>

    <SimpleGrid cols={{ base: 1, lg: 2 }} spacing="md">
      <Card withBorder padding="md" aria-label="Models breakdown">
        <Title order={4} mb="sm">Models &amp; Cache Efficiency</Title>
        {models.length === 0 ? (
          <Text size="sm" c="dimmed">No model breakdown available.</Text>
        ) : (
          <Table striped>
            <Table.Thead>
              <Table.Tr>
                <Table.Th>Model</Table.Th>
                <Table.Th style={{ textAlign: 'right' }}>Tokens</Table.Th>
                <Table.Th style={{ textAlign: 'right' }}>Cache Hit</Table.Th>
                <Table.Th style={{ textAlign: 'right' }}>Cost</Table.Th>
              </Table.Tr>
            </Table.Thead>
            <Table.Tbody>
              {models.map(m => {
                const denom = m.tokens.input + m.tokens.cacheRead;
                const hit = denom > 0 ? (m.tokens.cacheRead / denom) * 100 : 0;
                return (
                  <Table.Tr key={m.modelId}>
                    <Table.Td><Text size="sm" fw={500}>{m.modelId}</Text></Table.Td>
                    <Table.Td style={{ textAlign: 'right' }}>{formatTokens(m.totalTokens)}</Table.Td>
                    <Table.Td style={{ textAlign: 'right' }}>{hit.toFixed(0)}%</Table.Td>
                    <Table.Td style={{ textAlign: 'right' }}>{formatCost(m.costUsd)}</Table.Td>
                  </Table.Tr>
                );
              })}
            </Table.Tbody>
          </Table>
        )}
      </Card>

      <Card withBorder padding="md" aria-label="Usage limits overview">
        <Title order={4} mb="sm">Usage Limits</Title>
        {limits.length === 0 ? (
          <Text size="sm" c="dimmed">No usage limits reported.</Text>
        ) : (
          <Stack gap="sm">
            {limits.map((p, idx) => (
              <div key={`${p.provider}-${p.accountLabel}-${idx}`}>
                <Group justify="space-between" mb={4}>
                  <Text size="sm" fw={600}>{p.provider}{p.accountLabel ? ` (${p.accountLabel})` : ''}</Text>
                  {p.planLabel && <Badge size="xs" variant="light">{p.planLabel}</Badge>}
                </Group>
                <Stack gap={6}>
                  {(p.windows ?? []).filter(w => w.showMeter).map((w, wIdx) => {
                    const rem = w.remainingPercent ?? (w.usedPercent != null ? 100 - w.usedPercent : 0);
                    const color = rem <= 5 ? 'red' : rem <= 20 ? 'yellow' : 'teal';
                    return (
                      <div key={`${w.label}-${wIdx}`}>
                        <Group justify="space-between" mb={2}>
                          <Text size="xs" c="dimmed">{w.label || w.kind}</Text>
                          <Text size="xs" fw={600}>{Math.round(rem)}% left</Text>
                        </Group>
                        <Progress value={Math.max(0, Math.min(100, rem))} color={color} size="sm" />
                      </div>
                    );
                  })}
                </Stack>
              </div>
            ))}
          </Stack>
        )}
      </Card>
    </SimpleGrid>
  </Stack>;
}
