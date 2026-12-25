import { MantineProvider } from '@mantine/core';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, render, screen } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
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

it.each(['limits', 'periods'])('waits for the totals but not for the limits (%s pending)', async pending => {
  const period = { totalTokens: 42, costUsd: 1 };
  const stats = {
    periods: { today: period, month: period, allTime: period },
    limits: { providers: [] },
  };
  get.mockReturnValueOnce(new Promise(() => {}))
    .mockResolvedValueOnce({ source: 'Local', stats, pending })
    .mockResolvedValue({ source: 'Local', stats });
  render(<QueryClientProvider client={new QueryClient()}>
    <MantineProvider><UsageDashboard /></MantineProvider>
  </QueryClientProvider>);
  act(() => listeners.get('usage:changed')!());
  if (pending === 'periods') {
    expect(await screen.findByText('Loading usage history…')).toHaveAttribute('role', 'status');
    expect(screen.queryByLabelText('Today usage')).toBeNull();
    act(() => listeners.get('usage:changed')!());
  }
  expect(await screen.findByLabelText('Today usage')).toHaveTextContent('42 tokens');
  expect(screen.queryByRole('status')).toBeNull();
});

it.each(['cached', 'today'])('replaces %s totals without publishing unconfirmed costs', async pending => {
  const stats = (n: number) => {
    const period = { totalTokens: n, costUsd: 9 };
    return { periods: { today: period, month: period, allTime: period }, limits: { providers: [] } };
  };
  get.mockResolvedValueOnce({ source: 'Local', pending, stats: stats(42) })
    .mockResolvedValue({ source: 'Local', stats: stats(123) });
  render(<QueryClientProvider client={new QueryClient()}>
    <MantineProvider><UsageDashboard /></MantineProvider>
  </QueryClientProvider>);
  expect(await screen.findByText(pending === 'cached' ? /Showing the last snapshot/ : /Today is provisional/)).toHaveAttribute('role', 'status');
  expect(screen.getAllByText('42 tokens')).toHaveLength(pending === 'cached' ? 3 : 1);
  expect(screen.queryAllByText('$9.00')).toHaveLength(pending === 'cached' ? 3 : 0);
  act(() => listeners.get('usage:changed')!());
  expect(await screen.findByLabelText('Today usage')).toHaveTextContent('123 tokens');
  expect(screen.queryByRole('status')).toBeNull();
});
