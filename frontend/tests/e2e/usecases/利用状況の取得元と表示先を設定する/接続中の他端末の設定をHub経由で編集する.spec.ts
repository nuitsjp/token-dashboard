import { expect, test } from '@playwright/test';
import { execFileSync, spawn, type ChildProcess } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import WebSocket from 'ws';
import { localHome } from '../../support/local';
import { startServer } from '../../support/server';

const root = resolve(import.meta.dirname, '../../../../..');
const windows = process.platform === 'win32';
const agentBin = join(root, 'bin', 'token-dashboard-agent' + (windows ? '.exe' : ''));

const ingest = 'remote-cfg-e2e-ingest';
const read = 'remote-cfg-e2e-read';
const admin = 'remote-cfg-e2e-admin';

function freePort(): Promise<number> {
  return new Promise((accept, reject) => {
    const s = createServer();
    s.on('error', reject);
    s.listen(0, '127.0.0.1', () => {
      const addr = s.address();
      s.close(() => addr && typeof addr !== 'string' ? accept(addr.port) : reject(new Error('no port')));
    });
  });
}

async function wailsCall<T>(baseUrl: string, methodName: string, args: unknown[] = []): Promise<T> {
  const res = await fetch(baseUrl + '/wails/runtime', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'x-wails-client-id': 'e2e-seed' },
    body: JSON.stringify({ object: 0, method: 0, args: { 'call-id': crypto.randomUUID(), methodName, args } }),
  });
  if (!res.ok) throw new Error(`${methodName} failed: ${res.status} ${await res.text()}`);
  return res.json() as Promise<T>;
}

async function pushUsage(hubUrl: string, nodes: unknown[]) {
  await new Promise<void>((accept, reject) => {
    const ws = new WebSocket(hubUrl + '/api/v1/ws', { headers: { 'X-Ingest-Authorization': 'Bearer ' + ingest } });
    ws.on('error', reject);
    ws.on('message', raw => {
      const msg = JSON.parse(raw.toString());
      if (msg.type === 'session.ready') {
        ws.send(JSON.stringify({ type: 'usage.push', id: 'seed-1', payload: { nodes } }));
      } else if (msg.type === 'usage.result' && msg.id === 'seed-1') {
        ws.close();
        accept();
      }
    });
  });
}

function stopProc(child: ChildProcess | undefined) {
  if (!child || child.killed) return;
  try {
    if (windows && child.pid) {
      execFileSync('taskkill', ['/PID', String(child.pid), '/T', '/F'], { stdio: 'ignore' });
    } else {
      child.kill('SIGTERM');
    }
  } catch {
    // Ignore already exited processes.
  }
}

test('接続中の他端末の設定をHub経由で編集する', async ({ page }) => {
  test.setTimeout(90_000);
  const work = mkdtempSync(join(tmpdir(), 'td-remote-cfg-'));
  const { home, env } = localHome();
  const hubDir = join(work, 'hub');
  const pc1Dir = join(work, 'pc1');
  const pc2Dir = join(work, 'pc2');
  const pc3Dir = join(work, 'pc3');
  mkdirSync(hubDir);

  const hubPort = await freePort();
  const pc1Port = await freePort();
  const pc2Port = await freePort();
  const pc3Port = await freePort();
  const hubUrl = `http://127.0.0.1:${hubPort}`;
  const agentConfigPath = join(hubDir, 'agent.json');

  const now = new Date();
  const iso = now.toISOString();
  const offlineIso = new Date(now.getTime() - 2 * 60 * 60 * 1000).toISOString();
  const today = new Intl.DateTimeFormat('sv-SE').format(now);
  mkdirSync(join(hubDir, 'data', 'hub', 'nodes'), { recursive: true });
  writeFileSync(join(hubDir, 'data', 'hub', 'nodes', 'work-laptop.json'), JSON.stringify({
    schemaVersion: 1, nodeId: 'work-laptop', nodeName: 'Work-Laptop', displaySource: 'parent',
    updatedAt: offlineIso, lastSeenAt: offlineIso, days: { [today]: { tokens: { input: 50 } } },
  }));

  // Keep tokens in env only so we can verify UpdateRemote does not write them to agent.json.
  writeFileSync(agentConfigPath, JSON.stringify({
    hubId: 'home-ubuntu',
    nodeId: 'home-ubuntu-node',
    nodeName: 'home-ubuntu',
    dataDir: join(hubDir, 'data'),
    allowRemoteConfig: true,
    hub: { enabled: true, listen: `127.0.0.1:${hubPort}` },
    collector: { enabled: false, collectLimits: false },
  }, null, 2), { mode: 0o600 });

  const agent = spawn(agentBin, ['--config', agentConfigPath], {
    cwd: hubDir,
    windowsHide: true,
    stdio: 'ignore',
    env: {
      ...process.env,
      TOKEN_DASHBOARD_INGEST_TOKEN: ingest,
      TOKEN_DASHBOARD_READ_TOKEN: read,
      TOKEN_DASHBOARD_UPDATE_TOKEN: admin,
    },
  });

  const pc1 = await startServer(pc1Dir, pc1Port, env);
  const pc2 = await startServer(pc2Dir, pc2Port, env);
  const pc3 = await startServer(pc3Dir, pc3Port, env);

  try {
    await expect.poll(() => fetch(hubUrl + '/healthz').then(r => r.ok, () => false), { timeout: 15_000 }).toBe(true);

    async function configure(baseUrl: string, nodeName: string, opts: { allowConfig?: boolean; adminToken?: string }) {
      const saved = await wailsCall<{ roles: { nodeId: string; hubId: string } }>(baseUrl, 'token-monitor-turzx/internal/settings.Service.Get');
      await wailsCall(baseUrl, 'token-monitor-turzx/internal/settings.Service.Save', [{
        source: 'Hub', url: hubUrl, token: read, displayID: '', limitStyle: 'gauges',
        roles: {
          nodeId: saved.roles.nodeId, hubId: saved.roles.hubId, nodeName,
          collectorEnabled: true, collectLimits: true, hubEnabled: false, hubListen: '0.0.0.0:17321',
          upstreamEnabled: true, upstreamUrl: hubUrl, upstreamToken: ingest,
          displayEnabled: true, allowRemoteConfig: !!opts.allowConfig,
          upstreamUpdateToken: opts.adminToken ?? '',
        },
      }]);
      return saved.roles.nodeId;
    }

    const pc1Id = await configure(pc1.url, 'HOME-MAIN', { adminToken: admin });
    const pc2Id = await configure(pc2.url, 'Home-Mini', { allowConfig: true });
    const pc3Id = await configure(pc3.url, 'ZRFG067961', { allowConfig: false });

    await pushUsage(hubUrl, [
      { schemaVersion: 1, nodeId: pc1Id, nodeName: 'HOME-MAIN', displaySource: 'parent', updatedAt: iso, lastSeenAt: iso, days: { [today]: { tokens: { input: 100 } } } },
      { schemaVersion: 1, nodeId: pc2Id, nodeName: 'Home-Mini', displaySource: 'parent', updatedAt: iso, lastSeenAt: iso, days: { [today]: { tokens: { input: 200 } } } },
      { schemaVersion: 1, nodeId: pc3Id, nodeName: 'ZRFG067961', displaySource: 'parent', updatedAt: iso, lastSeenAt: iso, days: { [today]: { tokens: { input: 300 } } } },
    ]);

    const map = page.getByRole('group', { name: 'Device network' });
    const remotePanel = page.getByRole('complementary', { name: 'Remote device' });
    const save = remotePanel.getByRole('button', { name: 'Save', exact: true });

    await test.step('分岐条件', async () => {
      await page.setViewportSize({ width: 1330, height: 880 });
      await page.goto(pc1.url + '/#/connection');
      await expect(page.getByText('Receiving from Hub', { exact: true })).toBeVisible({ timeout: 15_000 });
      await expect(map.getByRole('button', { name: 'Edit Home-Mini' })).toBeVisible({ timeout: 15_000 });
    });

    await test.step('手順1', async () => {
      const before = await map.boundingBox();
      await map.getByRole('button', { name: 'Edit Hub connection' }).click();
      await expect(page.getByRole('complementary', { name: 'Hub connection' })).toBeVisible();
      await expect(page.getByText('Invite another device', { exact: true })).toBeVisible();
      await page.getByText('Device settings', { exact: true }).click();
      await expect(remotePanel).toBeVisible();
      expect(await map.boundingBox()).toEqual(before);

      await map.getByRole('button', { name: 'Edit Home-Mini' }).click();
      await expect(remotePanel).toBeVisible();
    });

    await test.step('手順2', async () => {
      await expect(remotePanel.getByRole('textbox', { name: 'Node name' })).toHaveValue('Home-Mini');
      await map.getByRole('button', { name: 'Inspect ZRFG067961' }).click();
      await expect(remotePanel.getByText('Not permitted', { exact: true })).toBeVisible();
      await expect(save).toHaveCount(0);

      await map.getByRole('button', { name: 'Inspect Work-Laptop' }).click();
      await expect(remotePanel.getByText('Offline', { exact: true })).toBeVisible();
      await expect(save).toHaveCount(0);
    });

    await test.step('手順3', async () => {
      await map.getByRole('button', { name: 'Edit Home-Mini' }).click();
      await remotePanel.getByRole('textbox', { name: 'Node name' }).fill('Home-Mini-Lab');
      await remotePanel.getByRole('switch', { name: 'Collect limits' }).click();
      await expect(page.getByRole('region', { name: 'Connection settings' })).toContainText('Preview');
      const diskBefore = JSON.parse(readFileSync(join(pc2Dir, 'settings.json'), 'utf8'));
      expect(diskBefore.roles.nodeName).toBe('Home-Mini');
    });

    await test.step('手順4', async () => {
      await save.click();
      await expect(remotePanel.getByText('Saved.', { exact: true })).toBeVisible({ timeout: 15_000 });
      await expect(map.getByRole('button', { name: 'Edit Home-Mini-Lab' })).toBeVisible();
      const diskAfter = JSON.parse(readFileSync(join(pc2Dir, 'settings.json'), 'utf8'));
      expect(diskAfter.roles.nodeName).toBe('Home-Mini-Lab');
      expect(diskAfter.roles.collectLimits).toBe(false);
      expect(diskAfter.roles.allowRemoteConfig).toBe(true);

      // Update Agent Hub settings via Device settings tab.
      await map.getByRole('button', { name: 'Edit Hub connection' }).click();
      await page.getByText('Device settings', { exact: true }).click();
      await remotePanel.getByRole('textbox', { name: 'Node name' }).fill('home-ubuntu-lab');
      await save.click();
      await expect(remotePanel.getByText('Saved.', { exact: true })).toBeVisible({ timeout: 15_000 });
      const agentRaw = readFileSync(agentConfigPath, 'utf8');
      expect(agentRaw).toContain('home-ubuntu-lab');
      expect(agentRaw).not.toContain(ingest);
      expect(agentRaw).not.toContain(read);
      expect(agentRaw).not.toContain(admin);
    });

    await test.step('受け入れ条件', async () => {
      // Wait for pc2 to finish reconnecting with a fresh session if needed.
      await expect(map.getByRole('button', { name: 'Edit Home-Mini-Lab' })).toBeVisible({ timeout: 15_000 });
      await map.getByRole('button', { name: 'Edit Home-Mini-Lab' }).click();
      await remotePanel.getByRole('textbox', { name: 'Node name' }).fill('Unsaved-Name');
      await remotePanel.getByRole('switch', { name: 'Display' }).click();
      await remotePanel.getByRole('switch', { name: 'Usage upload' }).click();
      await expect(remotePanel).toContainText('Keep Usage upload or Upstream Hub display enabled');
      await save.click();
      await expect(remotePanel.getByRole('alert')).toBeVisible();
      await expect(remotePanel.getByRole('textbox', { name: 'Node name' })).toHaveValue('Unsaved-Name');
      // Verify This PC settings were not overwritten by remote edits.
      const pc1Disk = JSON.parse(readFileSync(join(pc1Dir, 'settings.json'), 'utf8'));
      expect(pc1Disk.roles.nodeName).toBe('HOME-MAIN');
      // Non-admin pc3 sees Management token required when inspecting another node.
      await page.goto(pc3.url + '/#/connection');
      await expect(page.getByText('Receiving from Hub', { exact: true })).toBeVisible({ timeout: 15_000 });
      await map.getByRole('button', { name: 'Inspect Home-Mini' }).or(map.getByRole('button', { name: 'Inspect Home-Mini-Lab' })).first().click();
      await expect(remotePanel.getByText('Management token required', { exact: true })).toBeVisible();
    });
  } finally {
    await pc1.stop();
    await pc2.stop();
    await pc3.stop();
    stopProc(agent);
    for (const dir of [work, home]) rmSync(dir, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
  }
});
