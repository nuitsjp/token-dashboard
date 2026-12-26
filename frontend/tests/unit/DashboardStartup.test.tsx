import { MantineProvider } from '@mantine/core';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { getDashboard } from '../../src/features/analytics/queries';
import { localDate } from '../../src/features/analytics/metrics';
import { UsageDashboard } from '../../src/usecases/analyze-usage/UsageDashboard';
import { DesktopWidget } from '../../src/usecases/desktop-widget/DesktopWidget';

const get = vi.hoisted(() => vi.fn());
const getWidget = vi.hoisted(() => vi.fn());
const listeners = vi.hoisted(() => new Map<string, Set<() => void>>());
vi.mock('@bindings/token-monitor-turzx/internal/analytics/service', () => ({ GetDashboard: get, GetWidget: getWidget }));
vi.mock('@wailsio/runtime', () => ({
  Events: { On(name: string, fn: () => void) {
    if (!listeners.has(name)) listeners.set(name, new Set());
    listeners.get(name)!.add(fn);
    return () => listeners.get(name)?.delete(fn);
  } },
}));

afterEach(() => { cleanup(); get.mockReset(); getWidget.mockReset(); listeners.clear(); });

const usageChanged = () => act(() => listeners.get('usage:changed')!.forEach(fn => fn()));

const today = localDate(new Date());
const reading = (n: number, pending?: string) => {
  const period = { totalTokens: n * 1e6, costUsd: 9 };
  return {
    source: 'Local', ready: true, hubId: '', devices: [{ nodeId: 'local', nodeName: 'Demo PC', status: 'online', lastSeenAt: new Date().toISOString() }],
    periods: { today: period, month: period, allTime: period }, pending,
    history: pending && pending !== 'limits' ? undefined : {
      dates: [today], devices: ['local'], tools: ['codex', 'claude'], models: ['gpt-5', 'claude-opus-5'],
      rows: [[0, 0, 0, 0, 0, n * 1e6, 0, 0, 0, 0, 0, 9], [0, 0, 1, 1, 0, 1e6, 0, 3e6, 0, 0, 0, 2]],
    },
  };
};
const show = () => render(<QueryClientProvider client={new QueryClient()}>
  <MantineProvider><UsageDashboard /></MantineProvider>
</QueryClientProvider>);
const todayCard = () => screen.findByRole('button', { name: /^Today/ });

it('reuses only the requested history and drops it when the source changes', async () => {
  get.mockResolvedValueOnce({ ...reading(1), historyVersion: 'v1' })
    .mockResolvedValueOnce({ ...reading(1), historyVersion: 'v1', history: undefined, hubId: 'office' })
    .mockResolvedValueOnce({ source: 'Hub', ready: false });
  show();
  expect(await todayCard()).toHaveTextContent('5.0M tokens');
  expect(get).toHaveBeenLastCalledWith('');
  usageChanged();
  expect(await screen.findByText('Hub · office')).toBeInTheDocument();
  expect(get).toHaveBeenLastCalledWith('v1');
  expect(await todayCard()).toHaveTextContent('5.0M tokens');
  usageChanged();
  expect(await screen.findByText('Waiting for usage data from Hub…')).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: /^Today/ })).toBeNull();
});

it('applies inserts, updates and removals to the requested version without modifying cached rows', async () => {
  const client = new QueryClient();
  const load = () => client.fetchQuery(getDashboard());
  const old = reading(1);
  const row = old.history!.rows[0];
  const replacement = reading(3).history!.rows[0];
  const metadata = { ...old, history: undefined };
  get.mockResolvedValueOnce({ ...old, historyVersion: 'a' })
    .mockResolvedValueOnce({ ...metadata, historyVersion: 'b', historyPatch: { start: 0, remove: 1, rows: [replacement, row] } })
    .mockResolvedValueOnce({ ...metadata, historyVersion: 'c', historyPatch: { start: 1, remove: 1, rows: [] } })
    .mockResolvedValueOnce({ ...metadata, historyVersion: 'c' })
    .mockResolvedValueOnce({ ...metadata, historyVersion: 'd', historyPatch: { start: 0, remove: 1, rows: [row] } })
    .mockResolvedValueOnce({ ...metadata, historyVersion: 'e', historyPatch: { start: 2, remove: 0, rows: [] } });
  const first = await load();
  const inserted = await load();
  const removed = await load();
  expect(first.history?.rows).toHaveLength(2);
  expect(inserted.history?.rows).toEqual([replacement, row, old.history!.rows[1]]);
  expect(removed.history?.rows).toEqual([replacement, old.history!.rows[1]]);
  expect(removed.history?.rows?.[1]).toBe(first.history?.rows?.[1]);
  expect(removed).not.toHaveProperty('historyPatch');
  expect((await load()).history).toBe(removed.history);
  const changed = await load();
  expect(changed.history?.rows).toEqual(old.history!.rows);
  expect(removed.history?.rows?.[0]).toBe(replacement);
  expect((await load()).history).toBe(changed.history);
  expect(get.mock.calls.map(call => call[0])).toEqual(['', 'a', 'b', 'c', 'c', 'd']);
  client.clear();
});

it('refreshes the dashboard and the embedded widget once each per usage update', async () => {
  get.mockResolvedValueOnce(reading(1)).mockResolvedValue(reading(2));
  getWidget.mockResolvedValue({});
  render(<QueryClientProvider client={new QueryClient()}>
    <MantineProvider><UsageDashboard /><DesktopWidget onCollapse={() => {}} /></MantineProvider>
  </QueryClientProvider>);
  expect(await todayCard()).toHaveTextContent('5.0M tokens');
  expect(listeners.get('notifications:changed')?.size ?? 0).toBe(0);
  usageChanged();
  await waitFor(() => expect(screen.getByRole('button', { name: /^Today/ })).toHaveTextContent('6.0M tokens'));
  expect(get).toHaveBeenCalledTimes(2);
  expect(getWidget).toHaveBeenCalledTimes(2);
});

it.each(['limits', 'periods'])('waits for the totals but not for the limits (%s pending)', async pending => {
  get.mockReturnValueOnce(new Promise(() => {}))
    .mockResolvedValueOnce(reading(42, pending))
    .mockResolvedValue(reading(42));
  show();
  usageChanged();
  if (pending === 'periods') {
    expect(await screen.findByText('Loading usage history…')).toHaveAttribute('role', 'status');
    expect(screen.queryByRole('button', { name: /^Today/ })).toBeNull();
    usageChanged();
  }
  expect(await todayCard()).toHaveTextContent('46.0M tokens');
  expect(screen.queryByRole('status')).toBeNull();
});

it.each(['cached', 'today'])('replaces %s totals without publishing unconfirmed costs', async pending => {
  get.mockResolvedValueOnce(reading(42, pending)).mockResolvedValue(reading(123));
  show();
  expect(await screen.findByText(pending === 'cached' ? /Showing the last snapshot/ : /Today is provisional/)).toHaveAttribute('role', 'status');
  expect(screen.getAllByText('42.0M')).toHaveLength(pending === 'cached' ? 3 : 1);
  expect(screen.queryAllByText('$9.00')).toHaveLength(pending === 'cached' ? 3 : 0);
  usageChanged();
  expect(await todayCard()).toHaveTextContent('127M tokens');
  expect(screen.queryByRole('status')).toBeNull();
});

it('tells an empty history from a source that has not answered', async () => {
  get.mockResolvedValueOnce({ source: 'Hub', ready: false }).mockResolvedValue({ ...reading(1), history: { dates: [], devices: ['local'], tools: [], models: [], rows: [] } });
  show();
  expect(await screen.findByText('Waiting for usage data from Hub…')).toBeInTheDocument();
  usageChanged();
  expect(await screen.findByText('No daily history recorded yet.')).toBeInTheDocument();
});

it('keeps the chart tooltip and selected day in sync across group changes', async () => {
  get.mockResolvedValue(reading(42));
  show();
  const chart = await screen.findByRole('group', { name: 'Usage over time' });
  const latest = () => within(chart).getAllByRole('button').at(-1)!;
  fireEvent.pointerOver(latest());
  expect(screen.getByRole('tooltip')).toHaveTextContent('Codex');
  fireEvent.pointerOut(latest());
  expect(screen.queryByRole('tooltip')).toBeNull();
  fireEvent.click(latest());
  const by = within(screen.getByRole('group', { name: 'View by' }));
  fireEvent.click(by.getByRole('button', { name: 'Models' }));
  expect(latest()).toHaveAttribute('aria-pressed', 'true');
  fireEvent.focus(latest());
  expect(screen.getByRole('tooltip')).toHaveTextContent('gpt-5');
  fireEvent.blur(latest());
  fireEvent.click(latest());
  expect(latest()).toHaveAttribute('aria-pressed', 'false');
  fireEvent.click(by.getByRole('button', { name: 'Tools' }));
});

it('narrows everything by one click and keeps the selection across updates and screens', async () => {
  get.mockResolvedValueOnce(reading(42)).mockResolvedValue(reading(50));
  show();
  const usage = await screen.findByRole('region', { name: 'Usage' });
  fireEvent.click(within(usage).getByRole('button', { name: 'Codex' }));
  expect(await todayCard()).toHaveTextContent('42.0M tokens $9.00');
  expect(screen.getByRole('region', { name: 'Models' })).not.toHaveTextContent('claude-opus-5');
  // The other tools stay in the table to switch to.
  expect(within(usage).getByRole('button', { name: 'Claude' })).toBeInTheDocument();
  const metric = () => within(screen.getByRole('group', { name: 'Metric' })).getByRole('button', { name: 'Cost' });
  fireEvent.click(metric());
  usageChanged();
  await waitFor(() => expect(screen.getByRole('group', { name: 'Selected usage' })).toHaveTextContent('$9.00 50.0M tokens'));
  cleanup();
  show();
  expect(await screen.findByRole('button', { name: 'Remove Tool Codex' })).toBeInTheDocument();
  expect(metric()).toHaveAttribute('aria-pressed', 'true');
  fireEvent.click(screen.getByRole('button', { name: 'Clear' }));
  expect(screen.queryByRole('button', { name: /^Remove/ })).toBeNull();
  // Nothing measures the recent speed of a local reading.
  expect(screen.getByLabelText('Live status')).toHaveTextContent(/^1 of 1 device online$/);
  // With a single device there is nothing to group by Hub.
  expect(screen.queryByRole('region', { name: 'Hubs' })).toBeNull();
});
