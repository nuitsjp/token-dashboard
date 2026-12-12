import { describe, expect, it } from 'vitest';
import { belongsTo, cacheHit, dailySeries, hubGroups, totalVisibleTokens } from '../../src/features/analytics/metrics';
import type { NodeSummary } from '@bindings/token-monitor-turzx/internal/usage/models';

describe('totalVisibleTokens', () => {
  it('includes unclassified historical tokens in the daily total', () => {
    expect(totalVisibleTokens({ reasoning: 7, input: 100, output: 20, cacheRead: 30, cacheWrite: 10, unclassified: 40 })).toBe(200);
  });

  it('excludes reasoning from the total when every token is classified', () => {
    expect(totalVisibleTokens({ reasoning: 7, input: 100, output: 20, cacheRead: 30, cacheWrite: 10 })).toBe(160);
  });
});

it('preserves calendar gaps and distinguishes missing attribution from a reported zero', () => {
  const tokens = { reasoning: 7, input: 0, output: 0, cacheRead: 0, cacheWrite: 0 };
  const days = [
    { date: '2024-02-28', tokens, costUsd: 0, clients: { editor: { tokens, costUsd: 0 } } },
    { date: '2024-03-01', tokens: { ...tokens, unclassified: 5 }, costUsd: 1 },
  ];
  expect(dailySeries(days, 'editor', '2024-03-01', 3)).toEqual([
    { date: '2024-02-28', tokens: 0, costUsd: 0, recorded: true },
    { date: '2024-02-29', tokens: 0, costUsd: 0, recorded: false },
    { date: '2024-03-01', tokens: 0, costUsd: 0, recorded: false },
  ]);
  expect(dailySeries(days, '', '2024-03-01', 1)[0]).toMatchObject({ tokens: 5, costUsd: 1 });
  expect(cacheHit(tokens)).toBe('—');
  expect(cacheHit({ ...tokens, cacheRead: 3, input: 1 })).toBe('75%');
});

it('groups multi-hop devices once and still accepts any hub in their route', () => {
  const device = (via: string[]): NodeSummary => ({
    nodeId: 'id', nodeName: '', via, updatedAt: '', lastSeenAt: '', status: 'online',
    todayCostUsd: 3, todayTokens: 9, monthTokens: 12, monthCostUsd: 4, allTimeCostUsd: 8, allTimeTokens: 24,
  });
  const nested = device(['lab', 'office']);
  expect(belongsTo(nested, 'root', 'root')).toBe(false);
  expect(belongsTo(nested, 'lab', 'root')).toBe(true);
  expect(belongsTo(device([]), 'root', 'root')).toBe(true);
  expect(hubGroups([device([]), device(['office']), nested], 'root')).toMatchObject([
    { id: 'office', count: 2, online: 2, todayTokens: 18, monthCostUsd: 8, allTimeTokens: 48 },
    { id: 'root', count: 1, online: 1, todayCostUsd: 3 },
  ]);
});
