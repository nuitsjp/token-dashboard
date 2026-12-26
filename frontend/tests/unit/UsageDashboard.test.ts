import { describe, expect, it } from 'vitest';
import type { NodeSummary } from '@bindings/token-monitor-turzx/internal/usage/models';
import { totalVisibleTokens } from '../../src/features/analytics/metrics';
import { assignColors } from '../../src/usecases/analyze-usage/brands';
import {
  ago, axis, barsOf, byDay, change, compare, dayOf, group, groupBars, initialView, mega, money, previousOf, rangeOf, readHistory, sum, undecided,
  type Filter, type DayRows,
} from '../../src/usecases/analyze-usage/usage';

describe('totalVisibleTokens', () => {
  it('includes unclassified historical tokens in the daily total', () => {
    expect(totalVisibleTokens({ reasoning: 7, input: 100, output: 20, cacheRead: 30, cacheWrite: 10, unclassified: 40 })).toBe(200);
  });

  it('excludes reasoning from the total when every token is classified', () => {
    expect(totalVisibleTokens({ reasoning: 7, input: 100, output: 20, cacheRead: 30, cacheWrite: 10 })).toBe(160);
  });
});

const D = dayOf('2026-12-10');
const row = (day: number, tool: string, model: string, cost: number, by: 'both' | 'tool' | 'model' = 'both', device = 'pc'): DayRows => ({
  day, device, hub: 'root', tools: [tool], models: [model], start: 0, end: 1,
  rows: [[0, 0, 0, 0, { both: 0, tool: 1, model: 2 }[by], cost * 10, 0, 0, 0, 0, 0, cost]],
});
const costs = (rows: DayRows[], dim: 'tool' | 'model' | 'device', filter: Filter = {}) =>
  Object.fromEntries([...group(rows, dim, [D - 99, D], filter)].map(([name, entry]) => [name, entry.cost]));

it('reads the compact table and counts a multi-hop device under its last hub', () => {
  const node = (nodeId: string, via?: string[]) => ({ nodeId, via }) as NodeSummary;
  const rows = readHistory({
    dates: ['2026-12-10'], devices: ['a', 'b'], tools: ['codex'], models: ['gpt'],
    rows: [[0, 0, 0, 0, 0, 1, 2, 3, 4, 5, 6, 7], [0, 1, 0, -1, 1, 1, 0, 0, 0, 0, 0, 2]],
  }, [node('a'), node('b', ['lab', 'office'])], 'root');
  expect(rows).toMatchObject([{ day: D, device: 'a', hub: 'root' }, { day: D, device: 'b', hub: 'office' }]);
  expect(group(rows, 'tool', [D, D], { model: 'gpt' }).get('codex')).toMatchObject({
    input: 1, output: 2, read: 3, write: 4, reasoning: 5, unclassified: 6, tokens: 16, cost: 7,
  });
  expect(costs(rows, 'model', { tool: 'codex' })).toEqual({ gpt: 7, 'Not split by model': 2 });
  expect(readHistory(null, [], '')).toEqual([]);
});

it('keeps separate day and device runs, including a repeated date and an unattributed tool', () => {
  const rows = readHistory({
    dates: ['2026-12-10', '2026-12-09'], devices: ['a', 'b'], tools: ['codex'], models: ['gpt'],
    rows: [
      [0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 1], [0, 0, -1, -1, 0, 2, 0, 0, 0, 0, 0, 2],
      [1, 0, 0, 0, 0, 3, 0, 0, 0, 0, 0, 3], [1, 1, 0, 0, 0, 4, 0, 0, 0, 0, 0, 4],
      [0, 0, 0, 0, 0, 5, 0, 0, 0, 0, 0, 5],
    ],
  }, [], 'root');
  expect(costs(rows, 'tool', { device: 'a' })).toEqual({ codex: 9, Unattributed: 2 });
  expect(byDay(rows, { tool: 'codex' }).get(D)).toMatchObject({ tokens: 6, cost: 6 });
  expect(byDay(rows, { tool: 'Unattributed' }).has(D - 1)).toBe(false);
});

it('counts days without a joint breakdown once in every view and never guesses the combination', () => {
  const rows = [
    row(D, 'codex', 'gpt', 4), row(D, 'claude', 'opus', 1),
    // Yesterday only the separate totals are known.
    row(D - 1, 'codex', 'Unattributed', 6, 'tool'), row(D - 1, 'cursor', 'Unattributed', 2, 'tool'),
    row(D - 1, 'Unattributed', 'gpt', 5, 'model'), row(D - 1, 'Unattributed', 'opus', 3, 'model'),
  ];
  expect(costs(rows, 'tool')).toEqual({ codex: 10, claude: 1, cursor: 2 });
  expect(costs(rows, 'model')).toEqual({ gpt: 9, opus: 4 });
  expect(costs(rows, 'device')).toEqual({ pc: 13 });
  expect(costs(rows, 'model', { tool: 'codex' })).toEqual({ gpt: 4, 'Not split by model': 6 });
  expect(costs(rows, 'tool', { model: 'gpt' })).toEqual({ codex: 4, 'Not split by tool': 5 });
  expect(costs(rows, 'device', { model: 'gpt' })).toEqual({ pc: 9 });
  const both = { tool: 'codex', model: 'gpt' };
  expect(costs(rows, 'device', both)).toEqual({ pc: 4 });
  expect(undecided(rows, [D - 9, D], both, 'cost')).toBe(5);
  expect(undecided(rows, [D, D], both, 'cost')).toBe(0);
  expect(undecided(rows, [D - 9, D], { tool: 'codex' }, 'cost')).toBe(0);
  expect(byDay(rows, {}).get(D - 1)?.cost).toBe(8);
});

it('distinguishes missing labels from separate counts in the same history dictionary', () => {
  const rows = readHistory({
    dates: ['2026-12-10', '2026-12-09'], devices: ['a'], tools: ['codex'], models: ['gpt'],
    rows: [
      [0, 0, -1, 0, 0, 1, 0, 0, 0, 0, 0, 1], [0, 0, 0, -1, 0, 2, 0, 0, 0, 0, 0, 2],
      [1, 0, -1, 0, 2, 3, 0, 0, 0, 0, 0, 3], [1, 0, 0, -1, 1, 3, 0, 0, 0, 0, 0, 3],
    ],
  }, [], 'root');
  expect(costs(rows, 'tool', { model: 'gpt' })).toEqual({ Unattributed: 1, 'Not split by tool': 3 });
  expect(costs(rows, 'model', { tool: 'codex' })).toEqual({ Unattributed: 2, 'Not split by model': 3 });
});

it('compares periods of the same length and the same days of the previous month', () => {
  const day = (key: string) => dayOf(key), first = day('2025-01-01');
  const of = (period: '7d' | '30d' | 'month' | 'all', today: string) => {
    const view = { period, custom: null }, range = rangeOf(view, day(today), first);
    return [range, previousOf(view, range)];
  };
  expect(of('7d', '2026-12-10')).toEqual([[D - 6, D], [D - 13, D - 7]]);
  expect(of('month', '2026-12-10')).toEqual([[day('2026-12-01'), D], [day('2026-11-01'), day('2026-11-10')]]);
  // February is shorter than the first 31 days of March.
  expect(of('month', '2026-03-31')[1]).toEqual([day('2026-02-01'), day('2026-02-28')]);
  expect(of('all', '2026-12-10')[0]).toEqual([first, D]);
});

it('compares picked days with a usual day, and leaves out what the history cannot answer', () => {
  const rows = [row(D, 'codex', 'gpt', 30), ...Array.from({ length: 29 }, (_, i) => row(D - 1 - i, 'codex', 'gpt', 2))];
  const range: [number, number] = [D - 29, D], view = { ...initialView, metric: 'cost' as const, days: [D, D] as [number, number] };
  const base = (days: [number, number] | null, first: number) => compare(rows, { ...view, days }, range, first, 'tool', {}).base;
  expect(base([D, D], D - 29)?.get('codex')).toBe(2);
  expect(base(null, D - 29)).toBeNull();
  expect(base(null, D - 59)?.size).toBe(0);
  // Only days since the first record count as usual days.
  const recent = rows.filter(row => row.day > D - 3);
  expect(compare(recent, view, range, D - 2, 'tool', {}).base?.get('codex')).toBe(2);
  expect(base([D - 29, D], D - 29)).toBeNull();
});

it('draws long periods by month', () => {
  expect(barsOf([D - 1, D]).map(bar => bar.name)).toEqual(['Dec 9', 'Dec 10']);
  const months = barsOf([dayOf('2026-07-15'), D]);
  expect(months.map(bar => bar.name)).toEqual(['Jul 2026', 'Aug 2026', 'Sep 2026', 'Oct 2026', 'Nov 2026', 'Dec 2026']);
  expect(months[0].range).toEqual([dayOf('2026-07-15'), dayOf('2026-07-31')]);
  expect(months[5]).toMatchObject({ range: [dayOf('2026-12-01'), D], month: true });
  expect(axis(0)).toEqual([0]);
  expect(axis(43)).toEqual([0, 10, 20, 30, 40, 50]);
});

it.each([7, 150])('groups unsorted history into the same daily or monthly bars over %i days', length => {
  const start = D - length + 1;
  const rows = [
    row(D, 'a', 'x', 1), row(start - 1, 'a', 'x', 20), row(start, 'a', 'y', 2),
    row(D - 1, 'a', 'Unattributed', 4, 'tool'), row(D - 1, 'Unattributed', 'x', 4, 'model'),
    row(D + 1, 'a', 'x', 20), row(D, 'b', 'y', 20),
  ];
  const bars = groupBars(rows, 'model', barsOf([start, D]), { tool: 'a' });
  expect(bars.reduce((cost, bar) => cost + bar.total.cost, 0)).toBe(7);
  for (const bar of bars) {
    const groups = group(rows, 'model', bar.range, { tool: 'a' });
    expect(bar.groups).toEqual(groups);
    expect(bar.total).toEqual(sum(groups));
  }
});

it('writes tokens in millions and changes in words', () => {
  expect([0, 4_000, 60_000, 3_240_000, 12_836_400_000].map(mega)).toEqual(['0M', '<0.01M', '0.06M', '3.2M', '12,836M']);
  expect([0, 4.5, 1234.5].map(money)).toEqual(['$0.00', '$4.50', '$1,235']);
  expect([change(15, 10), change(9, 10), change(10, 10), change(26, 10), change(5, 0), change(0, 5)])
    .toEqual(['↑ 50%', '↓ 10%', '±0%', '↑ 2.6×', 'new', '—']);
  const now = Date.parse('2026-12-10T12:00:00Z');
  expect([ago('2026-12-07T11:00:00Z', now), ago('2026-12-10T11:00:00Z', now), ago('0001-01-01T00:00:00Z', now)]).toEqual([' 3 days', ' 1 hour', '']);
});

it('keeps the color of an item and never repeats one', () => {
  const before = assignColors('model', ['gpt-a', 'claude-a', 'gpt-b']);
  const after = assignColors('model', ['gpt-c', 'gpt-b', 'Unattributed', 'Not split by model', 'gpt-a']);
  expect(after.get('gpt-a')).toBe(before.get('gpt-a'));
  expect(after.get('gpt-b')).toBe(before.get('gpt-b'));
  expect([...after.keys()].sort()).toEqual(['gpt-a', 'gpt-b', 'gpt-c']);
  expect(new Set(after.values()).size).toBe(3);
  expect(assignColors('tool', ['codex']).get('codex')).toBe('#6d8dd5');
});

it('adds up groups', () => {
  expect(sum(group([row(D, 'a', 'x', 1), row(D, 'b', 'y', 2)], 'tool', [D, D], {}))).toMatchObject({ cost: 3, tokens: 30, last: D });
});

it('takes the first and last days from the selected history even with many rows', () => {
  const rows = Array<DayRows>(150_000).fill(row(D, 'a', 'x', 1));
  rows.push(row(D - 5, 'b', 'x', 2), row(D - 20, 'c', 'x', 3, 'both', 'other'), row(D - 2, 'b', 'x', 1));
  expect(sum(group(rows, 'tool', [D - 20, D], { device: 'pc' }))).toMatchObject({ first: D - 5, last: D, cost: 150_003 });
});
