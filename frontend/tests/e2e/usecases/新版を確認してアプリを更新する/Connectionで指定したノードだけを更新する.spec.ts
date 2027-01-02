import { expect, test } from '@playwright/test';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import WebSocket from 'ws';
import { startServer } from '../../support/server';
import { version, ingest, read, hash, hashIfPresent, freePort, signedBuilds, startAgent, stopAgent, type Agent } from '../../support/networkUpdate';

test('Connectionで指定したノードだけを更新する', async ({ page }) => {
  test.setTimeout(180_000);
  const work = mkdtempSync(join(tmpdir(), 'td-node-update-'));
  const data = join(work, 'desktop');
  const agents: Agent[] = [];
  const state: { app?: Awaited<ReturnType<typeof startServer>>; peer?: WebSocket } = {};
  let builds: ReturnType<typeof signedBuilds>;
  let jobPath: string;
  const requests: string[] = [];
  const map = page.getByRole('group', { name: 'Device network' });
  const card = (name: string) => map.locator('[data-kind]').filter({ has: page.getByText(name, { exact: true }) });
  const dialog = page.getByRole('dialog');
  const update = (name: string) => map.getByRole('button', { name: 'Update ' + name, exact: true });
  const confirm = dialog.getByRole('button', { name: 'Update', exact: true });
  try {
    await test.step('分岐条件', async () => {
      mkdirSync(data);
      builds = signedBuilds(work);
      const root = await startAgent(work, builds.current, 'root');
      agents.push(root);
      const relay = await startAgent(work, builds.current, 'relay', root);
      agents.push(relay);
      jobPath = join(root.dir, 'data', 'hub', 'last-update.json');
      const peer = state.peer = new WebSocket(relay.url + '/api/v1/ws', {
        headers: { 'X-Ingest-Authorization': 'Bearer ' + ingest },
      });
      peer.on('message', data => {
        const m = JSON.parse(data.toString());
        if (m.type === 'session.ready') {
          const iso = new Date().toISOString();
          const today = new Intl.DateTimeFormat('sv-SE').format(new Date());
          peer.send(JSON.stringify({ type: 'device.list', payload: [{ id: 'node:leaf', name: 'Leaf',
            role: 'Agent', version: '1.9.8', instance: 'leaf-1', supported: true, depth: 0 }] }));
          peer.send(JSON.stringify({ type: 'usage.push', id: 'seed', payload: { nodes: [{
            schemaVersion: 1, nodeId: 'leaf', nodeName: 'Leaf', version: '1.9.8', updatedAt: iso,
            lastSeenAt: iso, days: { [today]: { tokens: { input: 100 } } },
          }] } }));
        }
        if (m.type === 'update.apply') {
          requests.push(m.payload.target);
          peer.send(JSON.stringify({ type: 'update.failed', id: m.id, payload: 'node:leaf' }));
        }
      });
      state.app = await startServer(data, await freePort(), process.env, builds.after);
      await page.goto(state.app.url + '/#/connection');
      await page.getByRole('switch', { name: 'Usage upload' }).click();
      await page.getByLabel('Hub URL', { exact: true }).fill(root.url);
      await page.getByLabel('Read token', { exact: true }).fill(read);
      await page.getByLabel('Send token', { exact: true }).fill(ingest);
      await page.getByRole('button', { name: 'Save', exact: true }).click();
      await expect(page.getByText('Receiving from Hub')).toBeVisible({ timeout: 15_000 });
    });
    await test.step('手順1', async () => {
      await expect(card('relay')).toContainText('v1.9.9', { timeout: 15_000 });
      await expect(card('Leaf')).toContainText('v1.9.8');
      await expect(map.locator('[data-kind="pc"]')).toContainText('v' + version);
    });
    await test.step('手順2', async () => {
      await expect(update('relay')).toBeEnabled({ timeout: 15_000 });
      // Once this PC is in the list of the Hub as well, the list no longer changes during a confirmation.
      await expect(map.locator('[data-kind="pc"]')).toContainText('v' + version, { timeout: 15_000 });
      await expect(card('relay')).toContainText('→ v' + version);
      await expect(update('root')).toBeEnabled();
      await expect(update('Leaf')).toBeEnabled();
    });
    await test.step('手順3', async () => {
      await update('relay').click();
      await expect(dialog).toContainText('relay · v1.9.9 → v' + version);
      await dialog.getByRole('button', { name: 'Cancel' }).click();
      expect(existsSync(jobPath)).toBe(false);
      await update('Leaf').click();
      await confirm.click();
      await expect(card('Leaf')).toContainText('Update failed', { timeout: 15_000 });
      const retry = map.getByRole('button', { name: 'Retry Leaf' });
      await expect(retry).toBeEnabled();
      await retry.click();
      await confirm.click();
      await expect.poll(() => requests.length, { timeout: 15_000 }).toBe(2);
      await expect(update('relay')).toBeEnabled({ timeout: 15_000 });
      await update('relay').click();
    });
    await test.step('手順4', async () => {
      await confirm.click();
      await expect.poll(() => JSON.parse(readFileSync(jobPath, 'utf8')).devices
        .map((d: { id: string }) => d.id)).toEqual(['hub:relay']);
    });
    await test.step('手順5', async () => {
      await expect(card('relay')).toContainText(/Updating|Restarting/);
      await expect(update('root')).toBeDisabled();
    });
    await test.step('手順6', async () => {
      await expect(card('relay')).toContainText('Updated', { timeout: 30_000 });
      await expect(card('relay')).toContainText('v' + version);
      expect(hashIfPresent(agents[1].path)).toBe(hash(builds.next));
    });
    await test.step('受け入れ条件', async () => {
      expect(requests).toEqual(['node:leaf', 'node:leaf']);
      expect(hash(agents[0].path)).toBe(hash(builds.current));
      await expect(card('Leaf')).toContainText('v1.9.8');
      await page.reload();
      await expect(card('relay')).toContainText('Updated', { timeout: 15_000 });
      await expect(update('relay')).toHaveCount(0);
    });
  } finally {
    state.peer?.terminate();
    await state.app?.stop();
    for (const agent of agents) stopAgent(agent);
    rmSync(work, { recursive: true, force: true, maxRetries: 20, retryDelay: 100 });
  }
});
