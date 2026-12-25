import { MantineProvider } from '@mantine/core';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { localDate } from '../../src/features/analytics/metrics';
import { UsageDashboard } from '../../src/usecases/analyze-usage/UsageDashboard';

const get = vi.hoisted(() => vi.fn());
const listeners = vi.hoisted(() => new Map<string, () => void>());
vi.mock('@bindings/token-monitor-turzx/internal/analytics/service', () => ({ GetDashboard: get }));
vi.mock('@wailsio/runtime', () => ({
  Events: { On(name: string, fn: () => void) {
    listeners.set(name, fn);
    return () => listeners.delete(name);
  } },
}));

afterEach(() => { cleanup(); get.mockReset(); listeners.clear(); });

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

it.each(['limits', 'periods'])('waits for the totals but not for the limits (%s pending)', async pending => {
  get.mockReturnValueOnce(new Promise(() => {}))
    .mockResolvedValueOnce(reading(42, pending))
    .mockResolvedValue(reading(42));
  show();
  act(() => listeners.get('usage:changed')!());
  if (pending === 'periods') {
    expect(await screen.findByText('Loading usage history…')).toHaveAttribute('role', 'status');
    expect(screen.queryByRole('button', { name: /^Today/ })).toBeNull();
    act(() => listeners.get('usage:changed')!());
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
  act(() => listeners.get('usage:changed')!());
  expect(await todayCard()).toHaveTextContent('127M tokens');
  expect(screen.queryByRole('status')).toBeNull();
});

it('tells an empty history from a source that has not answered', async () => {
  get.mockResolvedValueOnce({ source: 'Hub', ready: false }).mockResolvedValue({ ...reading(1), history: { dates: [], devices: ['local'], tools: [], models: [], rows: [] } });
  show();
  expect(await screen.findByText('Waiting for usage data from Hub…')).toBeInTheDocument();
  act(() => listeners.get('usage:changed')!());
  expect(await screen.findByText('No daily history recorded yet.')).toBeInTheDocument();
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
  act(() => listeners.get('usage:changed')!());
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
