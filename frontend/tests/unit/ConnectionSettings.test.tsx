import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, renderHook, waitFor } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import type { RolesView } from '@bindings/token-monitor-turzx/internal/settings/models';
import { settingsKey } from '../../src/features/settings/queries';
import { ExitProvider } from '../../src/shared/ExitContext';
import { SettingsDraftProvider, useSettingsDraft } from '../../src/usecases/configure-hub/SettingsDraft';

const save = vi.hoisted(() => vi.fn());
vi.mock('@bindings/token-monitor-turzx/internal/settings/service', () => ({ Get: vi.fn(), Save: save }));

afterEach(() => { cleanup(); save.mockReset(); });

const displayURL = 'https://display.example.com';

function connection(roles: Partial<RolesView> = {}, source = 'Hub', url = displayURL) {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  const view = {
    source, url, tokenSet: !!url,
    roles: { collectorEnabled: true, upstreamEnabled: true, useDisplayHub: false, upstreamUrl: 'https://send.example.com', upstreamTokenSet: true, ...roles },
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

it('keeps the collector stopped when forwarding is enabled again', async () => {
  const draft = connection({ collectorEnabled: false, upstreamEnabled: false });
  act(() => draft.current.setUpstreamEnabled(true));
  expect(draft.current.collectorEnabled).toBe(false);
  act(() => draft.current.submitConnection());
  await waitFor(() => expect(draft.current.done).toBe(true));
  expect(save.mock.calls[0][0].roles).toMatchObject({ collectorEnabled: false, upstreamEnabled: true });
});

it('keeps equal URLs independent through a saved pause and a display URL edit', async () => {
  const draft = connection({ upstreamUrl: displayURL });
  const saved = draft.current.saved;
  save.mockResolvedValueOnce({ ...saved, roles: { ...saved.roles, upstreamEnabled: false } });
  act(() => draft.current.setUpstreamEnabled(false));
  act(() => draft.current.submitConnection());
  await waitFor(() => expect(draft.current.done).toBe(true));
  act(() => draft.current.setUpstreamEnabled(true));
  expect(draft.current.shared).toBe(false);
  act(() => draft.current.setURL('https://new.example.com'));
  expect(draft.current.destinationChanged).toBe(false);
  act(() => draft.current.submitConnection());
  await waitFor(() => expect(draft.current.done).toBe(true));
  expect(save.mock.calls[1][0].roles).toMatchObject({ useDisplayHub: false, upstreamUrl: displayURL });
});

it.each([true, false])('keeps the sharing choice (%s) after a pause in Local mode', async useDisplayHub => {
  const draft = connection({ useDisplayHub, upstreamUrl: displayURL, upstreamEnabled: false }, 'Local');
  act(() => draft.current.setUpstreamEnabled(true));
  const saved = draft.current.saved;
  save.mockResolvedValueOnce({ ...saved, roles: { ...saved.roles, upstreamEnabled: true } });
  act(() => draft.current.submitConnection());
  await waitFor(() => expect(draft.current.done).toBe(true));
  expect(save.mock.calls[0][0].roles).toMatchObject({ useDisplayHub, upstreamUrl: displayURL });
  act(() => draft.current.setSource('Hub'));
  expect(draft.current.shared).toBe(useDisplayHub);
});

it('decides sharing from the final Local URL when switching back to Hub', () => {
  const draft = connection({ useDisplayHub: true, upstreamUrl: displayURL }, 'Local');
  act(() => draft.current.setUpstreamUrl('https://other.example.com'));
  act(() => draft.current.setUpstreamUrl(displayURL + '/'));
  act(() => draft.current.setSource('Hub'));
  expect(draft.current.shared).toBe(true);
  act(() => draft.current.setSource('Local'));
  act(() => draft.current.setUpstreamUrl('https://other.example.com'));
  act(() => draft.current.setSource('Hub'));
  expect(draft.current.shared).toBe(false);
  expect(draft.current.upstreamUrl).toBe('https://other.example.com');
});

it('uses the first configured Hub as the default when setting up the other direction', () => {
  const reading = connection({ upstreamEnabled: false, upstreamUrl: '', upstreamTokenSet: false });
  act(() => reading.current.setUpstreamEnabled(true));
  expect(reading.current.shared).toBe(true);
  const sending = connection({}, 'Local', '');
  act(() => sending.current.setSource('Hub'));
  expect(sending.current.shared).toBe(true);
  expect(sending.current.url).toBe('https://send.example.com');
});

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
