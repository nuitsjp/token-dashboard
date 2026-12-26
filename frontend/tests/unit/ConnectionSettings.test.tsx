import { MantineProvider } from '@mantine/core';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import type { RolesView } from '@bindings/token-monitor-turzx/internal/settings/models';
import type { Overview, RemoteConfigView } from '@bindings/token-monitor-turzx/internal/fleet/models';
import { settingsKey } from '../../src/features/settings/queries';
import { ExitProvider, useExit } from '../../src/shared/ExitContext';
import { SettingsDraftProvider, useSettingsDraft } from '../../src/usecases/configure-hub/SettingsDraft';
import { ConnectionCanvas } from '../../src/usecases/configure-hub/ConnectionCanvas';
import { NodeUpdate, nodeVersions } from '../../src/usecases/configure-hub/NodeUpdate';

const api = vi.hoisted(() => ({
  Get: vi.fn(), Save: vi.fn(), HubAccess: vi.fn(), TestConnection: vi.fn(), CopyConnectionString: vi.fn(),
  Overview: vi.fn(), RemoteConfigStatus: vi.fn(), GetRemoteConfig: vi.fn(), SaveRemoteConfig: vi.fn(),
  CopyRemoteConnectionString: vi.fn(), TestRemoteConnection: vi.fn(), GetConnection: vi.fn(),
}));
const listeners = vi.hoisted(() => new Map<string, Set<() => void>>());
vi.mock('@wailsio/runtime', () => ({ Events: { On(name: string, refresh: () => void) {
  const callbacks = listeners.get(name) ?? new Set();
  listeners.set(name, callbacks);
  callbacks.add(refresh);
  return () => callbacks.delete(refresh);
} } }));
vi.mock('@bindings/token-monitor-turzx/internal/settings/service', () => api);
vi.mock('@bindings/token-monitor-turzx/internal/fleet/service', () => api);
vi.mock('@bindings/token-monitor-turzx/internal/analytics/service', () => api);
vi.mock('@bindings/token-monitor-turzx/internal/updates/service', () => ({}));

const upstream = 'http://parent:17321';
const sending = { upstreamUrl: upstream, upstreamEnabled: true, upstreamTokenSet: true };
const address = { address: 'https://home.ts.net', adapter: 'Tailscale Serve', virtual: false };
const invitation = 'td:hub=http%3A%2F%2Fparent%3A17321&send=send&read=read';
const agent: RemoteConfigView = {
  targetId: 'hub:parent', kind: 'agent', instance: 'one', nodeName: 'Parent',
  hubEnabled: true, collectorEnabled: false, collectLimits: true,
  hubIngestTokenEnv: true, hubReadTokenEnv: true, upstreamTokenEnv: true,
  inviteAddresses: [address], canInviteRead: true,
};

beforeEach(() => {
  vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Windows NT 10.0');
  vi.stubGlobal('ResizeObserver', class { observe() {} disconnect() {} unobserve() {} });
  api.HubAccess.mockResolvedValue({ state: 'Allowed', addresses: [address] });
  api.Overview.mockResolvedValue({ devices: [] });
  api.RemoteConfigStatus.mockResolvedValue({ access: 'admin', devices: [] });
  api.TestConnection.mockResolvedValue('Connected');
  api.TestRemoteConnection.mockResolvedValue('Connected');
});
afterEach(() => { cleanup(); vi.restoreAllMocks(); vi.unstubAllGlobals(); vi.resetAllMocks(); listeners.clear(); });

it('keeps the same screen when the first settings arrive', async () => {
  const client = new QueryClient();
  api.Get.mockResolvedValue({ source: 'Local', generation: 1 });
  function Screen() {
    const draft = useSettingsDraft();
    return <button>{draft?.saved.source ?? 'Loading'}</button>;
  }
  render(<QueryClientProvider client={client}>
    <SettingsDraftProvider><Screen /></SettingsDraftProvider>
  </QueryClientProvider>);
  const button = screen.getByRole('button', { name: 'Loading' });
  expect(await screen.findByRole('button', { name: 'Local' })).toBe(button);
});

function OtherSettings() {
  const draft = useSettingsDraft();
  return <button onClick={() => draft?.setDisplay('usb')}>{useExit().dirty ? 'Dirty' : 'Clean'}</button>;
}

function open(roles: Partial<RolesView> = {}, source = 'Local', url = '') {
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
  const saved = {
    source, url, tokenSet: !!url, generation: 1,
    roles: { nodeName: 'Laptop', collectorEnabled: true, collectLimits: true, displayEnabled: true,
      hubEnabled: false, upstreamEnabled: false, upstreamUrl: '', firewallProfiles: 2, ...roles },
  };
  api.GetConnection.mockResolvedValue({ source, upstream: { hubId: 'parent', nodeName: 'Parent' }, sendOK: true });
  client.setQueryData(settingsKey, saved);
  api.Save.mockImplementation(async req => {
    const previous = client.getQueryData<typeof saved>(settingsKey)!;
    return { ...previous, source: req.source, url: req.url, tokenSet: !!req.token || previous.tokenSet,
      roles: req.roles ? { ...previous.roles, ...req.roles,
        upstreamTokenSet: !!req.roles.upstreamToken || previous.roles.upstreamTokenSet } : previous.roles };
  });
  render(<QueryClientProvider client={client}>
    <MantineProvider env="test"><ExitProvider><SettingsDraftProvider>
      <ConnectionCanvas /><OtherSettings />
    </SettingsDraftProvider></ExitProvider></MantineProvider>
  </QueryClientProvider>);
  return { client, saved };
}

const toggle = (name: string) => screen.getByRole('switch', { name });
const click = (name: string) => fireEvent.click(screen.getByRole('button', { name }));
const edit = (name: string, value: string) => fireEvent.change(screen.getByLabelText(name), { target: { value } });
const enabled = () => waitFor(() => expect(toggle('Collector')).toBeEnabled());
const confirmed = async (name: string) => {
  const dialog = await screen.findByRole('dialog');
  fireEvent.click(within(dialog).getByRole('button', { name }));
};
function status(state = 'ready', instance = 'one') {
  api.RemoteConfigStatus.mockResolvedValue({ access: 'admin', devices: [
    { id: agent.targetId, name: 'Parent', state, kind: 'agent', instance },
  ] });
}
async function selectParent(view = agent) {
  status();
  api.GetRemoteConfig.mockResolvedValue(view);
  api.SaveRemoteConfig.mockImplementation(async req => ({ ...view, ...req }));
  open(sending, 'Hub', upstream);
  fireEvent.click(await screen.findByRole('button', { name: 'Edit Parent' }));
  await screen.findByDisplayValue('Parent');
}

it('matches device updates in graph order and requires a fresh review after a restart', async () => {
  const start = vi.fn();
  const item = { title: 'Laptop', id: 'pc', local: true, roles: {}, x: 0, y: 0, children: [] };
  const remote = { ...item, local: false, id: 'parent', targetId: 'hub:parent' };
  function deviceView(instance: string) {
    const device = { id: 'local', version: '1.0', instance, state: 'ready', supported: true, name: 'Laptop', role: 'Collector', depth: 1 };
    const view: Overview = { plan: 'plan', version: '2.0', localId: 'local', access: 'admin',
      devices: [{ ...device, id: 'hub:parent', version: '1.1' }, device] };
    const [local, parent] = nodeVersions([item, remote], view);
    expect(parent).toMatchObject({ id: 'hub:parent', version: '1.1' });
    return <MantineProvider env="test"><NodeUpdate name="Laptop" busy={false} device={local} start={start} /></MantineProvider>;
  }
  const { rerender } = render(deviceView('one'));
  click('Update Laptop');
  expect(await screen.findByText('Laptop · v1.0 → v2.0')).toBeInTheDocument();
  rerender(deviceView('two'));
  expect(screen.getByRole('button', { name: 'Update' })).toBeDisabled();
  await confirmed('Cancel');
  expect(start).not.toHaveBeenCalled();
  click('Update Laptop');
  await confirmed('Update');
  expect(start).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ id: 'local', instance: 'two', plan: 'plan' }), '2.0');
});

it('renders saved values, commits on Enter or blur and follows an external change', async () => {
  const { client, saved } = open();
  expect(screen.queryByText(/Preview|Unsaved changes|Saved\.|Remote updates|^Save$/)).toBeNull();
  const input = screen.getByLabelText('Node name');
  input.focus();
  edit('Node name', 'New name');
  expect(api.Save).not.toHaveBeenCalled();
  fireEvent.keyDown(input, { key: 'Enter' });
  await waitFor(() => expect(api.Save).toHaveBeenCalledTimes(1));
  expect(api.Save.mock.calls[0][0].roles.nodeName).toBe('New name');
  await enabled();
  act(() => client.setQueryData(settingsKey, { ...saved, roles: { ...saved.roles, nodeName: 'Outside' } }));
  await screen.findByDisplayValue('Outside');
  fireEvent.click(toggle('Collect limits'));
  await waitFor(() => expect(toggle('Collect limits')).not.toBeChecked());
  expect(api.Save.mock.calls[1][0].roles.nodeName).toBe('Outside');
  expect(api.HubAccess).not.toHaveBeenCalled();
});

it('isolates manual edits from other saves, cancels locally and resumes a saved upload immediately', async () => {
  open();
  fireEvent.click(toggle('Usage upload'));
  expect(screen.getByText('Clean')).toBeInTheDocument();
  edit('Hub URL', upstream);
  edit('Send token', 'send');
  expect(api.Save).not.toHaveBeenCalled();
  click('Dirty');
  await waitFor(() => expect(api.Save).toHaveBeenCalledTimes(1));
  expect(api.Save.mock.calls[0][0].roles).toBeUndefined();
  await enabled();
  expect(screen.getByLabelText('Hub URL')).toHaveValue(upstream);
  click('Cancel');
  expect(toggle('Usage upload')).not.toBeChecked();
  expect(screen.queryByRole('dialog')).toBeNull();
  fireEvent.click(toggle('Usage upload'));
  edit('Send token', 'send');
  edit('Read token', 'read');
  edit('Hub URL', upstream);
  expect(screen.getByLabelText('Send token')).toHaveValue('send');
  expect(screen.getByLabelText('Read token')).toHaveValue('read');
  click('Save');
  await screen.findByText('Connection details');
  expect(api.Save.mock.calls[1][0]).toMatchObject({ source: 'Hub', url: upstream, token: 'read',
    roles: { upstreamEnabled: true, upstreamToken: 'send' } });
  expect(screen.getByLabelText('Send token')).toHaveValue('');
  expect(screen.queryByText('Save')).toBeNull();
  fireEvent.click(toggle('Usage upload'));
  await confirmed('Cancel');
  expect(api.Save).toHaveBeenCalledTimes(2);
  fireEvent.click(toggle('Usage upload'));
  await confirmed('Disconnect');
  await waitFor(() => expect(toggle('Usage upload')).not.toBeChecked());
  fireEvent.click(toggle('Usage upload'));
  await waitFor(() => expect(api.Save).toHaveBeenCalledTimes(4));
  expect(api.Save.mock.calls[3][0].roles).toMatchObject({ upstreamEnabled: true, upstreamUrl: upstream, upstreamToken: '' });
});

it('applies firewall changes immediately and keeps Hub credentials scoped to their form', async () => {
  open();
  fireEvent.click(toggle('Hub'));
  await waitFor(() => expect(api.HubAccess).toHaveBeenCalledWith(true));
  await enabled();
  fireEvent.click(screen.getByLabelText('Domain'));
  await waitFor(() => expect(api.Save).toHaveBeenCalledTimes(2));
  expect(api.Save.mock.calls[1][0].roles.firewallProfiles).toBe(3);
  await enabled();
  edit('Listen address', '127.0.0.1:2345');
  edit('Hub read token', 'token');
  expect(screen.getByText('Save changes before inviting a device.')).toBeInTheDocument();
  edit('Hub name', 'Home');
  fireEvent.blur(screen.getByLabelText('Hub name'));
  await waitFor(() => expect(api.Save).toHaveBeenCalledTimes(3));
  expect(api.Save.mock.calls[2][0].roles).toMatchObject({ hubName: 'Home', hubListen: '0.0.0.0:17321', hubReadToken: '' });
  await enabled();
  click('Save');
  await screen.findByText('Clean');
  expect(api.Save.mock.calls[3][0].roles).toMatchObject({ hubListen: '127.0.0.1:2345', hubReadToken: 'token' });
  expect(screen.getByLabelText('Hub read token')).toHaveValue('');
  click('Copy connection string');
  expect(api.CopyConnectionString).toHaveBeenCalledWith(true, address.address, false);
  fireEvent.click(toggle('Hub'));
  await confirmed('Stop Hub');
  await waitFor(() => expect(toggle('Hub')).not.toBeChecked());
  expect(api.HubAccess.mock.calls.filter(([apply]) => apply)).toHaveLength(4);
});

it('keeps invalid input and restores a failed switch', async () => {
  open();
  api.Save.mockRejectedValueOnce({ code: 'VALIDATION', message: 'Check fields', fieldErrors: { 'roles.upstreamToken': 'Send required' } });
  fireEvent.click(toggle('Usage upload'));
  edit('Hub URL', upstream);
  click('Save');
  await screen.findByText('Send required');
  expect(screen.getByLabelText('Hub URL')).toHaveValue(upstream);
  click('Cancel');
  api.Save.mockRejectedValueOnce({ code: 'FAIL', message: 'Storage failed' });
  fireEvent.click(toggle('Collector'));
  await screen.findByText('Storage failed');
  expect(toggle('Collector')).toBeChecked();
});

it.each(['Collector', 'Display'])('confirms %s only when it cuts the parent link', async action => {
  open({ collectorEnabled: action !== 'Display' }, 'Hub', upstream);
  fireEvent.click(toggle(action));
  expect(api.Save).not.toHaveBeenCalled();
  await confirmed('Disconnect');
  await waitFor(() => expect(api.Save).toHaveBeenCalledTimes(1));
  expect(api.Save.mock.calls[0][0].source).toBe('Local');
});

it('keeps an active upload when switching display source or turning Display off', async () => {
  open({ ...sending, hubEnabled: true }, 'Hub', upstream);
  fireEvent.click(screen.getByText('This Hub'));
  await waitFor(() => expect(api.Save).toHaveBeenCalledTimes(1));
  await enabled();
  fireEvent.click(toggle('Display'));
  await waitFor(() => expect(toggle('Display')).not.toBeChecked());
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(api.Save.mock.calls[1][0].roles.upstreamEnabled).toBe(true);
});

it('probes and connects immediately with a pasted invitation', async () => {
  open();
  fireEvent.click(toggle('Usage upload'));
  click('+ Connect to a Hub');
  edit('Connection string', invitation);
  click('Test connection');
  await screen.findByText('Connected');
  expect(api.TestConnection).toHaveBeenCalledWith(upstream, 'send', 'read');
  click('Connect');
  await screen.findByText('Connection details');
  expect(api.Save).toHaveBeenCalledTimes(1);
  expect(api.Save.mock.calls[0][0]).toMatchObject({ source: 'Hub', token: 'read', roles: { upstreamEnabled: true, displayEnabled: true } });
});

it('selects the upstream agent directly, protects env credentials and executes actions on the target', async () => {
  await selectParent();
  expect(screen.queryByText(/Device settings|Windows Firewall|This PC's connection/)).toBeNull();
  expect(screen.queryByRole('switch', { name: 'Display' })).toBeNull();
  expect(screen.getByLabelText('Hub ingest token')).toBeDisabled();
  expect(screen.getByLabelText('Hub read token')).toBeDisabled();
  click('Copy connection string');
  expect(api.CopyRemoteConnectionString).toHaveBeenCalledWith('hub:parent', 'one', address.address, true);
  fireEvent.click(toggle('Usage upload'));
  expect(screen.getByLabelText('Send token')).toBeDisabled();
  expect(screen.queryByLabelText('Read token')).toBeNull();
  expect(screen.getAllByText('Set (env)')).toHaveLength(3);
  click('+ Connect to a Hub');
  edit('Connection string', invitation);
  click('Test connection');
  await screen.findByText('Connected');
  expect(api.TestRemoteConnection).toHaveBeenCalledWith('hub:parent', 'one', upstream, 'send', 'read');
  click('Connect');
  await waitFor(() => expect(api.SaveRemoteConfig).toHaveBeenCalledOnce());
  expect(api.SaveRemoteConfig.mock.calls[0][0]).toMatchObject({ targetId: 'hub:parent', upstreamEnabled: true, upstreamToken: '' });
  await enabled();
  fireEvent.click(toggle('Hub'));
  await screen.findByText(/cannot reconnect remotely/);
  await confirmed('Cancel');
  click('Back to this PC');
  expect(screen.getByLabelText('Node name')).toHaveValue('Laptop');
  expect(api.Save).not.toHaveBeenCalled();
});

it('reflects fleet events without remounting the form on reconnection', async () => {
  await selectParent();
  const input = screen.getByLabelText('Listen address');
  edit('Listen address', ':9999');
  status('ready', 'two');
  api.GetRemoteConfig.mockResolvedValue({ ...agent, instance: 'two', nodeName: 'Renamed' });
  act(() => listeners.get('fleet:changed')!.forEach(fn => fn()));
  await screen.findByDisplayValue('Renamed');
  expect(screen.getByLabelText('Listen address')).toBe(input);
  expect(input).toHaveValue(':9999');
  expect(api.Overview).toHaveBeenCalledTimes(2);
  act(() => listeners.get('connection:changed')!.forEach(fn => fn()));
  await waitFor(() => expect(api.RemoteConfigStatus).toHaveBeenCalledTimes(3));
  expect(api.Overview).toHaveBeenCalledTimes(3);
  click('Cancel');
  api.SaveRemoteConfig.mockRejectedValueOnce({ code: 'VALIDATION', message: 'Validation failed',
    fieldErrors: { collectorEnabled: 'tokscale binary was not found on this agent.' } });
  fireEvent.click(toggle('Collector'));
  await screen.findByText(/tokscale binary/);
  expect(toggle('Collector')).not.toBeChecked();
});

it('distinguishes an online legacy Hub without a fleet session from an offline Hub', async () => {
  api.RemoteConfigStatus.mockResolvedValue({ access: 'offline', devices: [] });
  open(sending, 'Hub', upstream);
  fireEvent.click(await screen.findByRole('button', { name: 'Inspect Parent' }));
  await screen.findByText('Unsupported');
  expect(screen.getByText(/This PC → Usage upload/)).toBeInTheDocument();
  expect(api.GetRemoteConfig).not.toHaveBeenCalled();
});

it.each([['offline', 'Offline'], ['unsupported', 'Unsupported'], ['conflict', 'ID conflict']])(
  'explains an unavailable parent (%s) and offers a return to this PC', async (state, label) => {
    status(state);
    open(sending, 'Hub', upstream);
    fireEvent.click(await screen.findByRole('button', { name: 'Inspect Parent' }));
    await screen.findByText(label);
    expect(screen.getByText(/This PC → Usage upload/)).toBeInTheDocument();
    expect(api.GetRemoteConfig).not.toHaveBeenCalled();
    click('Back to this PC');
    expect(screen.getByLabelText('Node name')).toHaveValue('Laptop');
  });

it('disconnects both upload and display on a remote Desktop', async () => {
  await selectParent({ ...agent, kind: 'desktop', displayEnabled: true, displaySource: 'Hub',
    upstreamUrl: 'http://top', upstreamEnabled: true, upstreamReadSet: true });
  expect(screen.getByLabelText('Read token')).toBeInTheDocument();
  expect(screen.queryByText('Windows Firewall')).toBeNull();
  fireEvent.click(toggle('Usage upload'));
  await screen.findByText(/cannot reconnect remotely/);
  expect(api.SaveRemoteConfig).not.toHaveBeenCalled();
  await confirmed('Disconnect');
  await waitFor(() => expect(api.SaveRemoteConfig).toHaveBeenCalledOnce());
  await waitFor(() => expect(screen.queryByText('This Hub')).toBeNull());
  expect(api.SaveRemoteConfig.mock.calls[0][0]).toMatchObject({
    targetId: 'hub:parent', displayEnabled: true, displaySource: 'Local', upstreamEnabled: false,
  });
});

it('shows fleet devices without usage history and keeps saved names off the local request', async () => {
  status();
  api.GetRemoteConfig.mockResolvedValue(agent);
  api.SaveRemoteConfig.mockImplementation(async req => ({ ...agent, ...req }));
  open({ hubEnabled: true });
  fireEvent.click(await screen.findByRole('button', { name: 'Edit Parent' }));
  await screen.findByDisplayValue('Parent');
  edit('Node name', 'Room');
  expect(screen.getByRole('button', { name: 'Edit Parent' })).toBeInTheDocument();
  fireEvent.blur(screen.getByLabelText('Node name'));
  await screen.findByRole('button', { name: 'Edit Room' });
  expect(api.Save).not.toHaveBeenCalled();
});

it('prefers an exact Hub ID over an earlier alias in the fleet', async () => {
  api.RemoteConfigStatus.mockResolvedValue({ access: 'admin', devices: [
    { id: 'node:other', hubId: 'parent', name: 'Alias', state: 'offline' },
    { id: 'hub:parent', name: 'Exact', state: 'ready' },
  ] });
  open(sending, 'Hub', upstream);
  expect(await screen.findByRole('button', { name: 'Edit Exact' })).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Inspect Alias' })).toBeNull();
});

it('keeps the display off when collection is resumed after a disconnection', async () => {
  open(sending, 'Hub', upstream);
  fireEvent.click(toggle('Collector'));
  await confirmed('Disconnect');
  await waitFor(() => expect(toggle('Collector')).not.toBeChecked());
  expect(toggle('Usage upload')).toBeDisabled();
  expect(toggle('Display')).not.toBeChecked();
  fireEvent.click(toggle('Collector'));
  await waitFor(() => expect(toggle('Collector')).toBeChecked());
  fireEvent.click(toggle('Usage upload'));
  await waitFor(() => expect(toggle('Usage upload')).toBeChecked());
  expect(toggle('Display')).not.toBeChecked();
});
