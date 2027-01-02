import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, renderHook, waitFor } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { useConnection } from '../../src/features/analytics/queries';
import { useNetworkUpdates } from '../../src/features/updates/queries';

const get = vi.hoisted(() => vi.fn());
const listeners = vi.hoisted(() => new Map<string, () => void>());
vi.mock('@bindings/token-monitor-turzx/internal/analytics/service', () => ({ GetConnection: get }));
vi.mock('@bindings/token-monitor-turzx/internal/fleet/service', () => ({ Overview: get }));
vi.mock('@bindings/token-monitor-turzx/internal/updates/service', () => ({}));
vi.mock('@wailsio/runtime', () => ({
  Events: { On(name: string, fn: () => void) {
    listeners.set(name, fn);
    return () => listeners.delete(name);
  } },
}));

afterEach(() => { cleanup(); get.mockReset(); listeners.clear(); });

it('coalesces usage and status events and does not fetch while previewing', async () => {
  const client = new QueryClient();
  get.mockResolvedValue({ todayTokens: 120, sendOK: true });
  const { result, rerender, unmount } = renderHook((active) => useConnection(1, active), {
    initialProps: true,
    wrapper: ({ children }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>,
  });
  await waitFor(() => expect(result.current.data?.todayTokens).toBe(120));
  get.mockResolvedValue({ todayTokens: 200, sendOK: false });
  act(() => {
    listeners.get('usage:changed')!();
    listeners.get('connection:changed')!();
  });
  await waitFor(() => expect(result.current.data?.todayTokens).toBe(200));
  expect(get).toHaveBeenCalledTimes(2);
  get.mockResolvedValue({ todayTokens: 200, sendOK: true });
  act(() => listeners.get('connection:changed')!());
  await waitFor(() => expect(result.current.data?.sendOK).toBe(true));
  rerender(false);
  expect(listeners.size).toBe(0);
  expect(get).toHaveBeenCalledTimes(3);
  get.mockResolvedValue({ todayTokens: 300, sendOK: true });
  rerender(true);
  await waitFor(() => expect(result.current.data?.todayTokens).toBe(300));
  unmount();
  expect(listeners.size).toBe(0);
});

it('does not lose an update during the first read', async () => {
  const client = new QueryClient();
  let finish!: (data: { todayTokens: number }) => void;
  const old = new Promise(resolve => { finish = resolve; });
  get.mockReturnValueOnce(old).mockResolvedValue({ todayTokens: 200 });
  const { result } = renderHook(() => useConnection(2, true), {
    wrapper: ({ children }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>,
  });
  act(() => listeners.get('usage:changed')!());
  await waitFor(() => expect(result.current.data?.todayTokens).toBe(200));
  await act(async () => finish({ todayTokens: 120 }));
  expect(result.current.data?.todayTokens).toBe(200);
});

it.each(['first', 'later'])('does not lose a device change during the %s read of the device list', async read => {
  const client = new QueryClient();
  let finish!: (view: { plan: string }) => void;
  const old = new Promise(resolve => { finish = resolve; });
  if (read === 'later') get.mockResolvedValueOnce({ plan: 'offline' });
  get.mockReturnValueOnce(old).mockResolvedValue({ plan: 'joined' });
  const { result } = renderHook(() => useNetworkUpdates(), {
    wrapper: ({ children }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>,
  });
  const change = () => act(() => listeners.get('fleet:changed')!());
  if (read === 'later') {
    await waitFor(() => expect(result.current.data?.plan).toBe('offline'));
    change();
  }
  change();
  await waitFor(() => expect(result.current.data?.plan).toBe('joined'));
  await act(async () => finish({ plan: 'before joining' }));
  expect(result.current.data?.plan).toBe('joined');
});
