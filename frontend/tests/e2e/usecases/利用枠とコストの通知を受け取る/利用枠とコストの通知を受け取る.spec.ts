import { expect, test } from '@playwright/test';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { startHub } from '../../support/hub';
import { shortIntervals } from '../../support/local';
import { startServer } from '../../support/server';

function todayStr() {
  const d = new Date();
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
}

test('利用枠とコストの通知を受け取る', async ({ page }) => {
  test.setTimeout(90_000);
  const dataDir = mkdtempSync(join(tmpdir(), 'td-notify-e2e-'));
  const hub = await startHub();
  let server = await startServer(dataDir, 34184, shortIntervals);
  const today = todayStr();

  const sendSnapshot = (remaining: number, costUsd: number, nodeMinutesAgo: number) => {
    const now = new Date();
    const seen = new Date(now.getTime() - nodeMinutesAgo * 60_000).toISOString();
    const iso = now.toISOString();
    hub.sendV1('snapshot', {
      hubId: 'home-ubuntu',
      generatedAt: iso,
      nodes: [{
        schemaVersion: 1,
        nodeId: 'work-win-b',
        nodeName: 'Work Windows B',
        updatedAt: seen,
        lastSeenAt: seen,
        days: {
          [today]: { tokens: { input: 10000, output: 1000, cacheRead: 0, cacheWrite: 0, reasoning: 0 }, costUsd },
        },
      }],
      limits: {
        providers: [{
          provider: 'claude', accountLabel: 'user@example.com', planLabel: 'Max',
          windows: [{ kind: 'session', label: '5-hour', showMeter: true, remainingPercent: remaining, usedPercent: 100 - remaining }],
        }],
      },
    });
  };

  try {
    await test.step('開始条件', async () => {
      await page.goto(server.url);
      await page.getByRole('link', { name: 'Connection' }).click();
      await page.getByRole('switch', { name: 'Usage upload', exact: true }).click();
      await page.getByRole('textbox', { name: 'Hub URL' }).fill(hub.url);
      await page.getByLabel('Send token', { exact: true }).fill('e2e-ingest');
      await page.getByLabel('Read token').fill('notify-read-token');
      await page.getByRole('button', { name: 'Save' }).click();
      await expect.poll(() => hub.streams()).toBe(1);
    });

    await test.step('手順1', async () => {
      await page.getByRole('link', { name: 'Notifications' }).click();
      const offline = page.getByRole('textbox', { name: 'Node offline alert' });
      const reset = page.getByRole('switch', { name: 'Notify on 100% reset' });
      await expect(offline).toHaveValue('0 min');
      await expect(reset).toHaveAttribute('aria-checked', 'false');
      const sound = page.getByRole('switch', { name: 'Notification sound' });
      await expect(sound).toHaveAttribute('aria-checked', 'false');
      await sound.click();
      await expect.poll(() => JSON.parse(readFileSync(join(dataDir, 'settings.json'), 'utf8')).notifications?.soundEnabled).toBe(true);
      const costInput = page.getByRole('textbox', { name: 'Daily cost limit' });
      await costInput.fill('5');
      await costInput.press('Enter');
      await expect.poll(() => JSON.parse(readFileSync(join(dataDir, 'settings.json'), 'utf8')).notifications?.dailyCostLimitUsd).toBe(5);
      await offline.fill('10');
      await offline.press('Enter');
      await expect.poll(() => JSON.parse(readFileSync(join(dataDir, 'settings.json'), 'utf8')).notifications?.nodeOfflineMinutes).toBe(10);
      await reset.click();
      await expect.poll(() => JSON.parse(readFileSync(join(dataDir, 'settings.json'), 'utf8')).notifications?.notifyReset).toBe(true);
    });

    await test.step('手順2', async () => {
      sendSnapshot(15, 8.5, 20);
      await expect(page.getByLabel('Alert history')).toContainText('Usage limit low');
      await expect(page.getByLabel('Alert history')).toContainText('Daily cost budget exceeded');
      await expect(page.getByLabel('Alert history')).toContainText('Node offline');
    });

    await test.step('手順3', async () => {
      sendSnapshot(3, 8.5, 0);
      await expect(page.getByLabel('Alert history')).toContainText('Usage limit critical');

      sendSnapshot(100, 8.5, 0);
      await expect(page.getByLabel('Alert history')).toContainText('Usage limit reset');
    });

    await test.step('手順4', async () => {
      await page.getByRole('button', { name: 'Clear' }).click();
      await expect(page.getByText('No alerts have been triggered.')).toBeVisible();

      await server.stop();
      server = await startServer(dataDir, 34184, shortIntervals);
      await page.goto(`${server.url}/#/notifications`);
      await expect(page.getByRole('switch', { name: 'Notification sound' })).toHaveAttribute('aria-checked', 'true');
      await expect(page.getByRole('textbox', { name: 'Daily cost limit' })).toHaveValue('$5');
      await expect(page.getByRole('textbox', { name: 'Node offline alert' })).toHaveValue('10 min');
      await expect(page.getByRole('switch', { name: 'Notify on 100% reset' })).toHaveAttribute('aria-checked', 'true');
    });

    await test.step('受け入れ条件', async () => {
      const saved = JSON.parse(readFileSync(join(dataDir, 'settings.json'), 'utf8'));
      expect(saved.notifications.enabled).toBe(true);
      expect(saved.notifications.dailyCostLimitUsd).toBe(5);
      expect(saved.notifications.nodeOfflineMinutes).toBe(10);
      expect(saved.notifications.notifyReset).toBe(true);
    });
  } finally {
    await server.stop();
    await hub.close();
    rmSync(dataDir, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
  }
});
