import { expect, test } from '@playwright/test';
import { rmSync } from 'node:fs';
import { join } from 'node:path';
import { startHub } from '../../support/hub';
import { localHome } from '../../support/local';
import { startServer } from '../../support/server';

test('タスクトレイで利用状況の概要を確認する', async ({ page }) => {
  test.setTimeout(90_000);
  const { home, env } = localHome();
  const dataDir = join(home, 'data');
  const hub = await startHub();
  const server = await startServer(dataDir, 34182, env);

  const sendLevel = (remaining: number, costUsd: number) => {
    hub.send('snapshot', {
      periods: {
        today: { totalTokens: 85_000, costUsd },
        month: { totalTokens: 450_000, costUsd: costUsd + 10 },
        allTime: { totalTokens: 900_000, costUsd: costUsd + 20 },
      },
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
      await page.getByLabel('Read token').fill('tray-read-token');
      await page.getByRole('button', { name: 'Save' }).click();
      await expect.poll(() => hub.streams(), { timeout: 15_000 }).toBe(1);
      sendLevel(82, 1.25);
    });

    await test.step('手順1', async () => {
      await page.goto(`${server.url}/#/popover`);
      await expect(page.getByRole('navigation', { name: 'Menu' })).toHaveCount(0);
      await expect(page.getByLabel('Tray quick summary')).toContainText('$1.25');
      await expect(page.getByLabel('Tray quick summary')).toContainText('82% left');
      await expect(page.getByLabel('Tray quick summary')).toContainText('ok');
      const tip = await page.getByLabel('Tray tooltip').textContent();
      expect(tip ?? '').toContain('$1.25');
      expect((tip ?? '').length).toBeLessThanOrEqual(127);
    });

    await test.step('手順2', async () => {
      sendLevel(15, 1.55);
      await expect(page.getByLabel('Tray quick summary')).toContainText('warn');
      await expect(page.getByLabel('Tray quick summary')).toContainText('15% left');

      sendLevel(4, 1.95);
      await expect(page.getByLabel('Tray quick summary')).toContainText('critical');
      await expect(page.getByLabel('Tray quick summary')).toContainText('4% left');
    });

    await test.step('手順3', async () => {
      await page.getByRole('link', { name: 'Open Dashboard' }).click();
      await expect(page.getByRole('heading', { name: 'Dashboard', level: 2 })).toBeVisible();
    });

    await test.step('受け入れ条件', async () => {
      await page.goto(`${server.url}/#/popover`);
      const tip = await page.getByLabel('Tray tooltip').textContent();
      expect(tip ?? '').toContain('4%');
      expect((tip ?? '').length).toBeLessThanOrEqual(127);
    });
  } finally {
    await server.stop();
    await hub.close();
    rmSync(home, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
  }
});
