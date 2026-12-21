import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, renderHook, waitFor } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import type { RolesView } from '@bindings/token-monitor-turzx/internal/settings/models';
import { settingsKey } from '../../src/features/settings/queries';
import { ExitProvider } from '../../src/shared/ExitContext';
import { SettingsDraftProvider, useSettingsDraft } from '../../src/usecases/configure-hub/SettingsDraft';

const save = vi.hoisted(() => vi.fn());
const access = vi.hoisted(() => vi.fn().mockResolvedValue({ state: 'Allowed', addresses: [] }));
vi.mock('@bindings/token-monitor-turzx/internal/settings/service', () => ({
  Get: vi.fn(), Save: save, HubAccess: access, TestConnection: vi.fn(),
}));

afterEach(() => { cleanup(); save.mockReset(); access.mockClear(); });

const displayURL = 'https://display.example.com';

function connection(roles: Partial<RolesView> = {}, source = 'Hub', url = displayURL) {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  const view = {
    source, url, tokenSet: !!url,
    roles: { displayEnabled: true, collectorEnabled: true, upstreamEnabled: true, useDisplayHub: false, upstreamUrl: 'https://send.example.com', upstreamTokenSet: true, ...roles },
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

it('only applies the selected firewall profiles after saving Hub settings', async () => {
  const draft = connection({ hubEnabled: false });
  act(() => draft.current.setHubEnabled(true));
  expect(draft.current.profiles).toBe(2);
  act(() => draft.current.setProfiles(3));
  expect(access).not.toHaveBeenCalled();
  act(() => draft.current.submitConnection());
  await waitFor(() => expect(access).toHaveBeenCalledWith(true));
  expect(save.mock.calls[0][0].roles.firewallProfiles).toBe(3);
});

it('keeps the collector stopped when forwarding is enabled again', async () => {
  const draft = connection({ collectorEnabled: false, hubEnabled: true, upstreamEnabled: false });
  act(() => draft.current.setUpstreamEnabled(true));
  expect(draft.current.collectorEnabled).toBe(false);
  act(() => draft.current.submitConnection());
  await waitFor(() => expect(draft.current.done).toBe(true));
  expect(save.mock.calls[0][0].roles).toMatchObject({ collectorEnabled: false, upstreamEnabled: true });
});

it('keeps Display off after restarting collection and upload until the user turns it on', async () => {
  const draft = connection({ upstreamUrl: displayURL, allowRemoteUpdate: true });
  act(() => draft.current.setCollectorEnabled(false));
  expect(draft.current.upstreamEnabled).toBe(false);
  expect(draft.current.displayEnabled).toBe(false);
  act(() => draft.current.setCollectorEnabled(true));
  act(() => draft.current.setUpstreamEnabled(true));
  expect(draft.current.displayEnabled).toBe(false);
  expect(draft.current.displayOffHint).toBeUndefined();
  const saved = draft.current.saved;
  save.mockResolvedValueOnce({ ...saved, source: 'Local', roles: { ...saved.roles, displayEnabled: false } });
  act(() => draft.current.submitConnection());
  await waitFor(() => expect(draft.current.displayOffHint).toContain('turn on Display and save'));
  expect(save.mock.calls[0][0].roles).toMatchObject({ upstreamEnabled: true, displayEnabled: false, allowRemoteUpdate: true });
  act(() => draft.current.setDisplayEnabled(true));
  expect(draft.current.source).toBe('Hub');
  expect(draft.current.displayOffHint).toBeDefined();
  act(() => draft.current.submitConnection());
  await waitFor(() => expect(draft.current.displayOffHint).toBeUndefined());
});

it('explains the missing prerequisite when Display cannot be turned on', () => {
  const upload = connection({ displayEnabled: false, upstreamUrl: displayURL }, 'Local', '');
  expect(upload.current.displayOffHint).toContain('read token');
  const stopped = connection({ collectorEnabled: false, upstreamEnabled: false, displayEnabled: false }, 'Local');
  expect(stopped.current.displayOffHint).toContain('Collector or Hub');
});

it('keeps one destination through a saved pause and an upstream URL edit', async () => {
  const draft = connection({ upstreamUrl: displayURL });
  const saved = draft.current.saved;
  save.mockResolvedValueOnce({ ...saved, roles: { ...saved.roles, upstreamEnabled: false } });
  act(() => draft.current.setUpstreamEnabled(false));
  act(() => draft.current.submitConnection());
  await waitFor(() => expect(draft.current.done).toBe(true));
  act(() => draft.current.setUpstreamEnabled(true));
  expect(draft.current.sameHub).toBe(true);
  act(() => draft.current.setUpstreamUrl('https://new.example.com'));
  expect(draft.current.destinationChanged).toBe(true);
  act(() => draft.current.submitConnection());
  await waitFor(() => expect(draft.current.done).toBe(true));
  expect(save.mock.calls[1][0].roles).toMatchObject({ useDisplayHub: false, upstreamUrl: 'https://new.example.com' });
});

it.each([true, false])('keeps the same upstream after a pause in Local mode (previous sharing %s)', async useDisplayHub => {
  const draft = connection({ useDisplayHub, upstreamUrl: displayURL, upstreamEnabled: false }, 'Local');
  act(() => draft.current.setUpstreamEnabled(true));
  const saved = draft.current.saved;
  save.mockResolvedValueOnce({ ...saved, roles: { ...saved.roles, upstreamEnabled: true } });
  act(() => draft.current.submitConnection());
  await waitFor(() => expect(draft.current.done).toBe(true));
  expect(save.mock.calls[0][0].roles).toMatchObject({ useDisplayHub: false, upstreamUrl: displayURL });
  act(() => draft.current.setSource('Hub'));
  expect(draft.current.sameHub).toBe(true);
});

it('uses the saved read token only for the matching upstream', () => {
  const draft = connection({ useDisplayHub: true, upstreamUrl: displayURL }, 'Local');
  act(() => draft.current.setUpstreamUrl('https://other.example.com'));
  act(() => draft.current.setUpstreamUrl(displayURL + '/'));
  act(() => draft.current.setSource('Hub'));
  expect(draft.current.sameHub).toBe(true);
  act(() => draft.current.setSource('Local'));
  act(() => draft.current.setUpstreamUrl('https://other.example.com'));
  act(() => draft.current.setSource('Hub'));
  expect(draft.current.sameHub).toBe(false);
  expect(draft.current.upstreamUrl).toBe('https://other.example.com');
});

it('uses the first configured Hub as the default when setting up the other direction', () => {
  const reading = connection({ upstreamEnabled: false, upstreamUrl: '', upstreamTokenSet: false });
  act(() => reading.current.setUpstreamEnabled(true));
  expect(reading.current.sameHub).toBe(true);
  const sending = connection({}, 'Local', '');
  act(() => sending.current.setToken('read'));
  act(() => sending.current.setSource('Hub'));
  expect(sending.current.sameHub).toBe(true);
  expect(sending.current.url).toBe('https://send.example.com');
});

it('changes both directions together and keeps their credentials separate', async () => {
  const draft = connection();
  act(() => draft.current.setUpstreamUrl('https://alternate.example.com'));
  act(() => draft.current.setUpstreamToken('alternate-ingest'));
  act(() => draft.current.setUpstreamUrl(displayURL));
  expect(draft.current.upstreamToken).toBe('');
  expect(draft.current.upstreamUrl).toBe(displayURL);
  act(() => draft.current.setToken('read'));
  act(() => draft.current.setUpstreamToken('ingest'));
  act(() => draft.current.submitConnection());
  await waitFor(() => expect(draft.current.done).toBe(true));
  expect(save.mock.calls[0][0]).toMatchObject({
    url: 'https://display.example.com', token: 'read',
    roles: { useDisplayHub: false, upstreamUrl: displayURL, upstreamToken: 'ingest' },
  });
  expect(draft.current.token).toBe('');
  expect(draft.current.upstreamToken).toBe('');
});

it('keeps the edited forwarding destination when switching to local display', async () => {
  const draft = connection();
  act(() => draft.current.setUpstreamToken('ingest'));
  act(() => draft.current.setUpstreamUrl('https://new.example.com'));
  expect(draft.current.upstreamToken).toBe('');
  act(() => draft.current.setSource('Local'));
  expect(draft.current.sameHub).toBe(false);
  act(() => draft.current.submitConnection());
  await waitFor(() => expect(draft.current.done).toBe(true));
  expect(save.mock.calls[0][0]).toMatchObject({
    source: 'Local',
    roles: { upstreamEnabled: true, useDisplayHub: false, upstreamUrl: 'https://new.example.com', upstreamToken: '' },
  });
});
