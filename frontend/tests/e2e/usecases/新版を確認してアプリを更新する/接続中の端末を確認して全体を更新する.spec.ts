import { expect, test } from '@playwright/test';
import { execFileSync, spawn, type ChildProcess } from 'node:child_process';
import { createHash } from 'node:crypto';
import { copyFileSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import WebSocket from 'ws';
import { startServer } from '../../support/server';

const root = resolve(import.meta.dirname, '../../../../..');
const windows = process.platform === 'win32';
const os = windows ? 'windows' : 'linux';
const arch = process.arch === 'arm64' ? 'arm64' : 'amd64';
const ext = windows ? '.exe' : '';
const binary = 'token-dashboard-agent' + ext;
const version = '2.0.0';
const admin = 'update-e2e-management';
const ingest = 'update-e2e-ingest';
const read = 'update-e2e-read';
const hash = (path: string) => createHash('sha256').update(readFileSync(path)).digest('hex');
function hashIfPresent(path: string): string | null {
  try {
    return hash(path);
  } catch (error) {
    const code = (error as NodeJS.ErrnoException).code;
    if (code === 'ENOENT' || code === 'EBUSY' || code === 'EPERM') return null;
    throw error;
  }
}

function freePort(): Promise<number> {
  return new Promise((accept, reject) => {
    const socket = createServer();
    socket.on('error', reject);
    socket.listen(0, '127.0.0.1', () => {
      const addr = socket.address();
      socket.close(() => addr && typeof addr !== 'string' ? accept(addr.port) : reject(new Error('no port')));
    });
  });
}

// Build two real Agents and a desktop server with a test-only signing key.
// Only the local fixture can sign or receive an update. No GitHub access is needed.
function signedBuilds(work: string) {
  const releases = join(work, 'releases');
  mkdirSync(releases);
  const key = join(work, 'test.key');
  const tool = join(work, 'release' + ext);
  const go = (...args: string[]) => execFileSync('go', args, { cwd: root, env: { ...process.env, CGO_ENABLED: '0' } });
  go('build', '-trimpath', '-o', tool, './cmd/release');
  const pub = execFileSync(tool, ['keygen', '-out', key], { encoding: 'utf8' }).trim().split(' ').pop();
  const build = (name: string, current: string, desktop = false) => {
    const output = join(work, name + ext);
    const flags = "-X 'main.buildVersion=" + current + "' -X 'main.buildUpdateSource=" + releases +
      "' -X 'main.buildUpdatePublicKey=" + pub + "'";
    go('build', '-trimpath', ...(desktop ? ['-tags', 'server,production'] : []), '-ldflags', flags,
      '-o', output, desktop ? '.' : './cmd/token-dashboard-agent');
    return output;
  };
  const current = build('old-agent', '1.9.9');
  const next = build('token-dashboard-agent', version);
  const zip = join(releases, 'token-dashboard-agent-' + version + '-' + os + '-' + arch + '.zip');
  execFileSync('python', ['-m', 'zipfile', '-c', zip, next]);
  const installer = join(releases, 'test-setup.exe');
  writeFileSync(installer, 'server-only local installer fixture');
  function sign(file: string, ...options: string[]) {
    execFileSync(tool, ['manifest', '-key', key, '-installer', file, '-app-id', 'io.github.nuitsjp.token-dashboard',
      '-version', version, '-out', releases, ...options]);
  }
  sign(zip, '-agent-os', os, '-arch', arch);
  sign(installer, '-arch', arch);
  if (windows) copyFileSync(join(root, 'bin/resvg.dll'), join(work, 'resvg.dll'));
  return { current, next, before: build('before', '1.9.9', true), after: build('after', version, true) };
}

interface Agent { child: ChildProcess; path: string; url: string; dir: string }

async function startAgent(work: string, exe: string, name: string, parent?: Agent): Promise<Agent> {
  const dir = join(work, name);
  mkdirSync(dir);
  const listen = '127.0.0.1:' + await freePort();
  const path = join(dir, binary);
  copyFileSync(exe, path);
  const config = {
    nodeName: name, hubId: name, dataDir: join(dir, 'data'), allowRemoteUpdate: true,
    hub: { enabled: true, listen, ingestToken: ingest, readToken: read, updateToken: admin },
    upstream: parent && { enabled: true, url: parent.url, ingestToken: ingest },
  };
  writeFileSync(join(dir, 'agent.json'), JSON.stringify(config), { mode: 0o600 });
  const child = spawn(path, ['--config', 'agent.json'], { cwd: dir, windowsHide: true, stdio: 'ignore', env: { ...process.env,
    TOKEN_DASHBOARD_INGEST_TOKEN: ingest, TOKEN_DASHBOARD_READ_TOKEN: read, TOKEN_DASHBOARD_UPDATE_TOKEN: admin,
    TOKEN_DASHBOARD_UPSTREAM_INGEST_TOKEN: ingest, TOKEN_DASHBOARD_UPSTREAM_UPDATE_TOKEN: '' } });
  const url = 'http://' + listen;
  try {
    await expect.poll(() => fetch(url + '/healthz').then(r => r.ok, () => false), { timeout: 15_000 }).toBe(true);
  } catch (error) {
    child.kill();
    throw error;
  }
  return { child, path, url, dir };
}

function stopAgent(agent: Agent) {
  // Linux exec retains the PID. Windows starts a successor process, so only
  // match the executable in this test's unique temporary directory.
  if (!windows) { agent.child.kill(); return; }
  execFileSync('powershell.exe', ['-NoProfile', '-NonInteractive', '-Command',
    'Get-Process token-dashboard-agent -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq $env:TEST_AGENT_EXE } | Stop-Process; exit 0'],
  { env: { ...process.env, TEST_AGENT_EXE: agent.path }, windowsHide: true });
}

test('接続中の端末を確認して全体を更新する', async ({ page }) => {
  test.setTimeout(180_000);
  const work = mkdtempSync(join(tmpdir(), 'td-network-update-'));
  const data = join(work, 'desktop');
  const agents: Agent[] = [];
  const state: { app?: Awaited<ReturnType<typeof startServer>>; peer?: WebSocket } = {};
  let builds: ReturnType<typeof signedBuilds>;
  let hub: Agent;
  let relay: Agent;
  let jobPath = '';
  const review = page.getByRole('button', { name: 'Review all devices', exact: true });
  const dialog = page.getByRole('dialog');
  const guest = { id: 'node:guest', name: 'Guest', version: '1.9.9', role: 'Agent', instance: 'guest-1', supported: true, enabled: true, depth: 0 };
  const disabled = { ...guest, id: 'node:disabled', name: 'Locked', instance: 'other', enabled: false };
  const report = (list: typeof guest[]) => state.peer!.send(JSON.stringify({ type: 'device.list', payload: list }));
  const requests: string[] = [];
  let rejected = false;
  try {
    await test.step('分岐条件', async () => {
      mkdirSync(data);
      builds = signedBuilds(work);
      hub = await startAgent(work, builds.current, 'root');
      agents.push(hub);
      relay = await startAgent(work, builds.current, 'relay', hub);
      agents.push(relay);
      jobPath = join(hub.dir, 'data', 'hub', 'last-update.json');
      // Only the refusing peer is simulated. The Hub and relay will replace
      // their own binaries and reconnect with a different instance identifier.
      const peer = state.peer = new WebSocket(relay.url + '/api/v1/ws', {
        headers: { 'X-Ingest-Authorization': 'Bearer ' + ingest },
      });
      peer.on('message', data => {
        const m = JSON.parse(data.toString());
        if (m.type === 'session.ready') {
          report([guest, disabled]);
          peer.send(JSON.stringify({ type: 'update.request', id: 'invalid', payload: { origin: guest.id, version } }));
        }
        if (m.type === 'update.rejected' && m.id === 'invalid') rejected = true;
        if (m.type === 'update.apply') {
          requests.push(m.payload.target);
          peer.send(JSON.stringify({ type: 'update.failed', id: m.id, payload: guest.id }));
        }
      });
      await expect.poll(() => rejected).toBe(true);
      expect(existsSync(jobPath)).toBe(false);
      state.app = await startServer(data, await freePort(), process.env, builds.before);
    });
    await test.step('手順1', async () => {
      await page.goto(state.app!.url);
      await page.getByRole('link', { name: 'Connection' }).click();
      await expect(page.getByRole('button', { name: 'Update this PC' })).toBeVisible();
      await expect(review).toHaveCount(0);
      await page.getByRole('switch', { name: 'Usage upload' }).click();
      await page.getByLabel('Hub URL', { exact: true }).fill(hub.url);
      await page.getByLabel('Read token', { exact: true }).fill(read);
      await page.getByLabel('Send token', { exact: true }).fill(ingest);
      await page.getByText('Remote updates', { exact: true }).click();
      await page.getByLabel('Upstream update token', { exact: true }).fill(admin);
      await page.getByRole('button', { name: 'Save', exact: true }).click();
      await expect(review).toBeVisible({ timeout: 15_000 });
      await expect(page.getByRole('button', { name: 'Update this PC' })).toBeVisible();
      // The operator can still update the network after updating this PC.
      await state.app!.stop();
      state.app = await startServer(data, await freePort(), process.env, builds.after);
      await page.goto(state.app.url);
      await expect(review).toBeVisible({ timeout: 15_000 });
      await expect(page.getByRole('button', { name: 'Update this PC' })).toHaveCount(0);
    });
    await test.step('手順2', async () => {
      await review.click();
      await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeFocused();
      await expect(dialog.getByText('Will restart', { exact: true })).toHaveCount(3);
      await expect(dialog.getByText('Not allowed')).toBeVisible();
      await expect(dialog.getByText('Up to date')).toBeVisible();
      await dialog.getByRole('button', { name: 'Cancel' }).click();
      expect(existsSync(jobPath)).toBe(false);
      await review.click();
      report([guest]);
      await dialog.getByRole('button', { name: 'Review again' }).click({ timeout: 15_000 });
      await expect(dialog.getByText('Offline', { exact: true })).toBeVisible();
    });
    await test.step('手順3', async () => {
      await dialog.getByRole('button', { name: 'Update and restart on 3 devices' }).click();
      await expect.poll(() => requests).toEqual([guest.id]);
      await expect.poll(() => hashIfPresent(relay.path), { timeout: 30_000 }).toBe(hash(builds.next));
      await expect.poll(() => hashIfPresent(hub.path), { timeout: 30_000 }).toBe(hash(builds.next));
    });
    await test.step('手順4', async () => {
      const results = page.getByRole('button', { name: 'View results', exact: true });
      await expect(results).toBeVisible({ timeout: 30_000 });
      if (!await dialog.isVisible()) await results.click();
      await expect(dialog.getByText('Updated', { exact: true })).toHaveCount(2);
      await expect(dialog.getByText('Update failed', { exact: true })).toHaveCount(1);
      await expect(dialog.getByText('Offline', { exact: true })).toHaveCount(1);
      await page.reload();
      await results.click({ timeout: 15_000 });
      await expect(dialog.getByText('Updated', { exact: true })).toHaveCount(2);
    });
    await test.step('受け入れ条件', async () => {
      const stored = readFileSync(jobPath, 'utf8');
      expect(JSON.parse(stored)).toMatchObject({ running: false, version });
      expect(stored).not.toContain(admin);
      expect(readFileSync(join(data, 'settings.json'), 'utf8')).not.toContain(admin);
      expect(requests).toEqual([guest.id]);
      for (const agent of agents) expect(hash(agent.path + '.td-previous')).toBe(hash(builds.current));
    });
  } finally {
    state.peer?.terminate();
    await state.app?.stop();
    for (const agent of agents) stopAgent(agent);
    rmSync(work, { recursive: true, force: true, maxRetries: 20, retryDelay: 100 });
  }
});
