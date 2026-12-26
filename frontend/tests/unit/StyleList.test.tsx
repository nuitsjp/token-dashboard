import { MantineProvider } from '@mantine/core';
import { focusManager, QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { StyleList } from '../../src/usecases/browse-styles/StyleList';

const api = vi.hoisted(() => ({
  list: vi.fn(), preview: vi.fn(), listeners: new Set<() => void>(),
  large: ['gauges', 'bars'],
  small: ['bars-35-landscape', 'bars-35-portrait', 'gauges-35-landscape', 'gauges-35-portrait'],
  compatible: [] as string[],
}));
vi.mock('@bindings/token-monitor-turzx/internal/desktop/service', () => ({}));
vi.mock('@bindings/token-monitor-turzx/internal/styles/service', () => ({ List: api.list }));
vi.mock('../../src/features/display/queries', () => ({
  stylePreview: api.preview,
  subscribePreview: (refresh: () => void) => {
    api.listeners.add(refresh);
    return () => api.listeners.delete(refresh);
  },
}));
vi.mock('../../src/usecases/configure-hub/SettingsDraft', () => {
  const themes = [
    ...api.large.map(id => ({ id, width: 1920, height: 462 })),
    ...api.small.map(id => ({ id, width: 320, height: 480 })),
  ];
  return { useSettingsDraft: () => ({
    saved: { themes, presentation: {}, compatibleThemeIDs: api.compatible },
    fields: {}, style: api.compatible[0],
  }) };
});

function show() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(<StyleList disabled={false} />, {
    wrapper: ({ children }) => <QueryClientProvider client={client}><MantineProvider env="test">{children}</MantineProvider></QueryClientProvider>,
  });
}
const update = () => act(() => api.listeners.forEach(refresh => refresh()));
const requests = () => api.preview.mock.calls.map(([id]) => id);

beforeEach(() => {
  api.compatible = api.large;
  api.list.mockResolvedValue([]);
  api.preview.mockImplementation(async (id: string) => 'preview/' + id);
});
afterEach(() => { cleanup(); focusManager.setFocused(undefined); vi.resetAllMocks(); api.listeners.clear(); });

it('waits for the catalog, renders only visible groups and refreshes a reopened group', async () => {
  let finish!: (items: unknown[]) => void;
  api.list.mockReturnValueOnce(new Promise(resolve => { finish = resolve; }));
  show();
  expect(screen.getByRole('button', { name: 'Gauges' })).toHaveAttribute('aria-pressed', 'true');
  expect(api.preview).not.toHaveBeenCalled();
  finish([{ id: 'missing', name: 'Missing', unavailable: true }]);
  await screen.findByRole('img', { name: 'Bars preview' });
  expect(screen.getByText('Style unavailable')).toBeInTheDocument();
  expect(requests()).toEqual(api.large);

  const summary = screen.getByText('TURZX 3.5-inch (4)');
  fireEvent.click(summary);
  await screen.findByRole('img', { name: 'Bars Portrait preview' });
  expect(screen.getByRole('button', { name: 'Bars Portrait' })).toBeDisabled();
  expect(requests()).toEqual([...api.large, ...api.small]);
  api.preview.mockClear();
  fireEvent.click(summary);
  await waitFor(() => expect(api.listeners.size).toBe(1));
  api.preview.mockImplementation(async (id: string) => 'fresh/' + id);
  update();
  await waitFor(() => expect(screen.getByAltText('Bars preview')).toHaveAttribute('src', 'fresh/bars'));
  expect(requests()).toEqual(api.large);
  fireEvent.click(summary);
  expect(await screen.findByAltText('Bars Portrait preview')).toHaveAttribute('src', 'fresh/bars-35-portrait');
  expect(requests()).toEqual([...api.large, ...api.small]);
});

it('coalesces events during a render and switches subscriptions when the target device changes', async () => {
  let finish!: (url: string) => void;
  api.preview.mockReturnValueOnce(new Promise(resolve => { finish = resolve; }));
  const { rerender, unmount } = show();
  await waitFor(() => expect(requests()).toEqual(api.large));
  update();
  update();
  expect(requests()).toEqual(api.large);
  finish('first');
  await waitFor(() => expect(screen.getByAltText('Gauges preview')).toHaveAttribute('src', 'preview/gauges'));
  expect(requests()).toEqual([...api.large, ...api.large]);
  api.preview.mockClear();
  api.compatible = api.small;
  rerender(<StyleList disabled={false} />);
  await screen.findByAltText('Gauges Portrait preview');
  expect(requests()).toEqual(api.small);
  unmount();
  expect(api.listeners.size).toBe(0);
});

it('suspends image requests while collapsed and refreshes visible cards once on return', async () => {
  const { unmount } = show();
  await screen.findByRole('img', { name: 'Bars preview' });
  api.preview.mockClear();
  act(() => focusManager.setFocused(false));
  update();
  update();
  expect(requests()).toEqual([]);
  act(() => focusManager.setFocused(undefined));
  await waitFor(() => expect(requests()).toEqual(api.large));
  unmount();
  act(() => { focusManager.setFocused(false); focusManager.setFocused(undefined); });
  expect(requests()).toEqual(api.large);
});
