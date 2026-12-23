import { expect, test } from '@playwright/test';
import { execFileSync, spawn, type ChildProcess } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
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

  // Use the suite's dedicated ports. Windows can reuse a released ephemeral port
  // for outgoing connections while the other three processes are starting.
  const hubPort = 34185;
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
    hub: { enabled: true, listen: `0.0.0.0:${hubPort}` },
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
    },
  });

  const servers: Awaited<ReturnType<typeof startServer>>[] = [];
  try {
    const pc1 = await startServer(pc1Dir, 34186, env);
    servers.push(pc1);
    const pc2 = await startServer(pc2Dir, 34187, env);
    servers.push(pc2);
    const pc3 = await startServer(pc3Dir, 34188, env);
    servers.push(pc3);
    await expect.poll(() => fetch(hubUrl + '/healthz').then(r => r.ok, () => false), { timeout: 15_000 }).toBe(true);

    async function configure(baseUrl: string, nodeName: string) {
      const saved = await wailsCall<{ roles: { nodeId: string; hubId: string } }>(baseUrl, 'token-monitor-turzx/internal/settings.Service.Get');
      await wailsCall(baseUrl, 'token-monitor-turzx/internal/settings.Service.Save', [{
        source: 'Hub', url: hubUrl, token: read, displayID: '', limitStyle: 'gauges',
        roles: {
          nodeId: saved.roles.nodeId, hubId: saved.roles.hubId, nodeName,
          collectorEnabled: true, collectLimits: true, hubEnabled: false, hubListen: '0.0.0.0:17321',
          upstreamEnabled: true, upstreamUrl: hubUrl, upstreamToken: ingest,
          displayEnabled: true,
        },
      }]);
      return saved.roles.nodeId;
    }

    const pc1Id = await configure(pc1.url, 'HOME-MAIN');
    const pc2Id = await configure(pc2.url, 'Home-Mini');
    const pc3Id = await configure(pc3.url, 'ZRFG067961');

    await pushUsage(hubUrl, [
      { schemaVersion: 1, nodeId: pc1Id, nodeName: 'HOME-MAIN', displaySource: 'parent', updatedAt: iso, lastSeenAt: iso, days: { [today]: { tokens: { input: 100 } } } },
      { schemaVersion: 1, nodeId: pc2Id, nodeName: 'Home-Mini', displaySource: 'parent', updatedAt: iso, lastSeenAt: iso, days: { [today]: { tokens: { input: 200 } } } },
      { schemaVersion: 1, nodeId: pc3Id, nodeName: 'ZRFG067961', displaySource: 'parent', updatedAt: iso, lastSeenAt: iso, days: { [today]: { tokens: { input: 300 } } } },
    ]);

    const map = page.getByRole('group', { name: 'Device network' });
    const remotePanel = page.getByRole('complementary', { name: 'Remote device' });
    const save = remotePanel.getByRole('button', { name: 'Save', exact: true });

    const name = remotePanel.getByLabel('Node name');
    const back = remotePanel.getByRole('button', { name: 'Back to this PC' });
    const edit = (device: string) => map.getByRole('button', { name: 'Edit ' + device, exact: true });
    const disk = (dir: string) => JSON.parse(readFileSync(join(dir, 'settings.json'), 'utf8'));

    await test.step('分岐条件', async () => {
      await page.setViewportSize({ width: 1330, height: 880 });
      await page.goto(pc1.url + '/#/connection');
      await expect(page.getByText('Receiving from Hub', { exact: true })).toBeVisible({ timeout: 15_000 });
      for (const device of ['home-ubuntu', 'Home-Mini', 'ZRFG067961']) {
        await expect(edit(device)).toBeVisible({ timeout: 15_000 });
      }
    });

    await test.step('手順1', async () => {
      const before = await map.boundingBox();
      const zoom = page.getByRole('group', { name: 'Network zoom' });
      const scale = await zoom.innerText();
      await edit('home-ubuntu').click();
      await expect(name).toHaveValue('home-ubuntu');
      await expect(page.getByText('Device settings', { exact: true })).toHaveCount(0);
      await expect(page.getByLabel('Hub inspector mode')).toHaveCount(0);
      await back.click();
      await expect(page.getByLabel('Node name')).toHaveValue('HOME-MAIN');
      await edit('Home-Mini').click();
      await expect(name).toHaveValue('Home-Mini');
      expect(await map.boundingBox()).toEqual(before);
      expect(await zoom.innerText()).toEqual(scale);
    });

    await test.step('手順2', async () => {
      await expect(remotePanel.getByRole('switch', { name: 'Display' })).toBeChecked();
      await edit('home-ubuntu').click();
      await expect(remotePanel.getByText('Invite another device')).toBeVisible();
      await expect(remotePanel.getByLabel('Connection address').locator('option:checked')).toContainText('Hostname');
      await expect(remotePanel.getByRole('switch', { name: 'Display' })).toHaveCount(0);
      await remotePanel.getByText('Advanced settings').click();
      await expect(remotePanel.getByText('Set (env)', { exact: true })).toHaveCount(2);
      await expect(remotePanel.getByLabel('Hub ingest token')).toBeDisabled();
      await expect(remotePanel.getByLabel('Hub read token')).toBeDisabled();
      await map.getByRole('button', { name: 'Inspect Work-Laptop' }).click();
      await expect(remotePanel.getByText('Offline', { exact: true })).toBeVisible();
      await expect(save).toHaveCount(0);
      await back.click();
    });

    await test.step('手順3', async () => {
      await edit('Home-Mini').click();
      await name.fill('Home-Mini-Lab');
      await name.press('Enter');
      await expect.poll(() => disk(pc2Dir).roles.nodeName).toBe('Home-Mini-Lab');
      await remotePanel.getByRole('switch', { name: 'Collect limits' }).click();
      await expect.poll(() => disk(pc2Dir).roles.collectLimits).toBe(false);
      await expect(edit('Home-Mini-Lab')).toBeVisible();
      await edit('home-ubuntu').click();
      await name.fill('home-ubuntu-lab');
      await name.press('Enter');
      await expect.poll(() => JSON.parse(readFileSync(agentConfigPath, 'utf8')).nodeName).toBe('home-ubuntu-lab');
      await remotePanel.getByRole('button', { name: 'Copy connection string' }).click();
      await expect(remotePanel.getByText('Copied. Paste on the new device.')).toBeVisible();
      await expect(remotePanel).not.toContainText(ingest);
      await remotePanel.getByRole('switch', { name: 'Usage upload' }).click();
      await remotePanel.getByText('+ Connect to a Hub').click();
      await remotePanel.getByPlaceholder('Paste a connection string').fill('td:' + new URLSearchParams({ hub: hubUrl, send: ingest }));
      await remotePanel.getByRole('button', { name: 'Test connection' }).click();
      await expect(remotePanel.getByText('Connected', { exact: true })).toBeVisible();
      const agentRaw = readFileSync(agentConfigPath, 'utf8');
      expect(agentRaw).not.toContain(ingest);
      expect(agentRaw).not.toContain(read);
    });

    await test.step('手順4', async () => {
      await edit('Home-Mini-Lab').click();
      const upload = remotePanel.getByRole('switch', { name: 'Usage upload' });
      const dialog = page.getByRole('dialog');
      await upload.click();
      await expect(dialog).toContainText('cannot reconnect remotely');
      await dialog.getByRole('button', { name: 'Cancel' }).click();
      await expect(upload).toBeChecked();
      expect(disk(pc2Dir).roles.upstreamEnabled).toBe(true);
      await upload.click();
      await dialog.getByRole('button', { name: 'Disconnect' }).click();
      await expect.poll(() => !!disk(pc2Dir).roles.upstreamEnabled).toBe(false);
      expect(disk(pc2Dir).source).toBe('Local');
      await expect(edit('Home-Mini-Lab')).toHaveCount(0);
    });

    await test.step('受け入れ条件', async () => {
      await edit('ZRFG067961').click();
      const before = disk(pc3Dir);
      await remotePanel.getByText('Connection details').click();
      await remotePanel.getByLabel('Hub URL').fill('http://invalid/path');
      await save.click();
      await expect(remotePanel.getByRole('alert')).toBeVisible();
      expect(disk(pc3Dir)).toEqual(before);
      expect(disk(pc1Dir).roles.nodeName).toBe('HOME-MAIN');
      await page.goto(pc3.url + '/#/connection');
      await edit('HOME-MAIN').click();
      await expect(name).toHaveValue('HOME-MAIN');
    });
  } finally {
    await Promise.all(servers.map(server => server.stop()));
    stopProc(agent);
    for (const dir of [work, home]) rmSync(dir, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
  }
});
