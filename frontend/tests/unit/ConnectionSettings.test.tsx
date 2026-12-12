import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, renderHook, waitFor } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { settingsKey } from '../../src/features/settings/queries';
import { ExitProvider } from '../../src/shared/ExitContext';
import { SettingsDraftProvider, useSettingsDraft } from '../../src/usecases/configure-hub/SettingsDraft';

const save = vi.hoisted(() => vi.fn());
vi.mock('@bindings/token-monitor-turzx/internal/settings/service', () => ({ Get: vi.fn(), Save: save }));

afterEach(() => { cleanup(); save.mockReset(); });

function connection() {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  const view = {
    source: 'Hub', url: 'https://display.example.com', tokenSet: true,
    roles: { upstreamEnabled: true, useDisplayHub: false, upstreamUrl: 'https://send.example.com', upstreamTokenSet: true },
  };
  client.setQueryData(settingsKey, view);
  save.mockResolvedValue(view);
  const { result } = renderHook(() => useSettingsDraft()!, {
    wrapper: ({ children }) => <QueryClientProvider client={client}>
      <ExitProvider><SettingsDraftProvider>{children}</SettingsDraftProvider></ExitProvider>
    </QueryClientProvider>,
  });
  return result;
}

it('shares only the display URL and keeps the separate destination draft', async () => {
  const draft = connection();
  act(() => draft.current.setUpstreamUrl('https://alternate.example.com'));
  act(() => draft.current.setUpstreamToken('alternate-ingest'));
  act(() => draft.current.setUseDisplayHub(true));
  expect(draft.current.upstreamToken).toBe('');
  act(() => draft.current.setUseDisplayHub(false));
  expect(draft.current.upstreamUrl).toBe('https://alternate.example.com');
  act(() => draft.current.setUseDisplayHub(true));
  act(() => draft.current.setToken('read'));
  act(() => draft.current.setUpstreamToken('ingest'));
  act(() => draft.current.submitConnection());
  await waitFor(() => expect(draft.current.done).toBe(true));
  expect(save.mock.calls[0][0]).toMatchObject({
    url: 'https://display.example.com', token: 'read',
    roles: { useDisplayHub: true, upstreamUrl: '', upstreamToken: 'ingest' },
  });
  expect(draft.current.token).toBe('');
  expect(draft.current.upstreamToken).toBe('');
});

it('keeps Local forwarding independent of an unsaved display Hub change', async () => {
  const draft = connection();
  act(() => draft.current.setUseDisplayHub(true));
  act(() => draft.current.setUpstreamToken('ingest'));
  act(() => draft.current.setURL('https://new.example.com'));
  expect(draft.current.upstreamToken).toBe('');
  act(() => draft.current.setSource('Local'));
  expect(draft.current.shared).toBe(false);
  act(() => draft.current.submitConnection());
  await waitFor(() => expect(draft.current.done).toBe(true));
  expect(save.mock.calls[0][0]).toMatchObject({
    source: 'Local',
    roles: { upstreamEnabled: true, useDisplayHub: false, upstreamUrl: 'https://send.example.com', upstreamToken: '' },
  });
});
