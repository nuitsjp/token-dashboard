import { expect, test } from '@playwright/test';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import WebSocket from 'ws';
import { startServer } from '../../support/server';
import { version, admin, ingest, read, hash, hashIfPresent, freePort, signedBuilds, startAgent, stopAgent, type Agent } from '../../support/networkUpdate';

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
      const menu = page.getByRole('navigation', { name: 'Menu' });
      const localUpdate = menu.getByRole('button', { name: `Update to v${version}` });
      await expect(localUpdate).toBeEnabled();
      await expect(page.getByRole('main').getByRole('button', { name: /^Update to v/ })).toHaveCount(0);
      await expect(review).toHaveCount(0);
      await page.getByRole('switch', { name: 'Usage upload' }).click();
      await expect(localUpdate).toBeDisabled();
      await page.getByLabel('Hub URL', { exact: true }).fill(hub.url);
      await page.getByLabel('Read token', { exact: true }).fill(read);
      await page.getByLabel('Send token', { exact: true }).fill(ingest);
      await page.getByText('Remote updates', { exact: true }).click();
      await page.getByLabel('Upstream update token', { exact: true }).fill(admin);
      await page.getByRole('button', { name: 'Save', exact: true }).click();
      await expect(review).toBeVisible({ timeout: 15_000 });
      await expect(localUpdate).toBeEnabled();
      // The operator can still update the network after updating this PC.
      await state.app!.stop();
      state.app = await startServer(data, await freePort(), process.env, builds.after);
      await page.goto(state.app.url);
      await expect(review).toBeVisible({ timeout: 15_000 });
      await expect(localUpdate).toHaveCount(0);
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
