import { expect, test } from '@playwright/test';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { startHub } from '../../support/hub';
import { shortIntervals } from '../../support/local';
import { saveLargeDisplayFixture, startServer } from '../../support/server';

test('デスクトップウィジェットで利用状況を常時表示する', async ({ page }) => {
  test.setTimeout(90_000);
  const dataDir = mkdtempSync(join(tmpdir(), 'td-widget-e2e-'));
  saveLargeDisplayFixture(dataDir);
  const hub = await startHub();
  let server = await startServer(dataDir, 34183, shortIntervals);

  const pushUsage = () => {
    hub.send('snapshot', {
      periods: {
        today: { totalTokens: 64_000, costUsd: 0.95 },
        month: { totalTokens: 320_000, costUsd: 8.50 },
        allTime: { totalTokens: 900_000, costUsd: 24.0 },
      },
      limits: {
        providers: [{
          provider: 'claude', accountLabel: 'user@example.com', planLabel: 'Max',
          windows: [{ kind: 'session', label: '5-hour', showMeter: true, remainingPercent: 68, usedPercent: 32 }],
        }],
      },
    });
  };

  try {
    await test.step('開始条件', async () => {
      await page.goto(server.url);
      await page.getByRole('link', { name: 'Connection' }).click();
      await page.getByRole('textbox', { name: 'Data source' }).click();
      await page.getByRole('option', { name: 'Hub' }).click();
      await page.getByRole('textbox', { name: 'Hub URL' }).fill(hub.url);
      await page.getByLabel('Access token').fill('widget-read-token');
      await page.getByRole('button', { name: 'Save' }).click();
      await expect(page.getByText('Saved.')).toBeVisible();
      await expect.poll(() => hub.streams()).toBe(1);
      pushUsage();
    });

    await test.step('手順1', async () => {
      await page.getByRole('link', { name: 'Settings' }).click();
      const sw = page.getByRole('switch', { name: 'Show desktop widget' });
      await expect(sw).toHaveAttribute('aria-checked', 'false');
      await sw.click();
      await expect(sw).toHaveAttribute('aria-checked', 'true');

      await page.goto(`${server.url}/#/widget`);
      await expect(page.getByRole('navigation', { name: 'Menu' })).toHaveCount(0);
      await expect(page.getByLabel('Desktop widget')).toContainText('$0.95');
      await expect(page.getByLabel('Desktop widget')).toContainText('68%');
    });

    await test.step('手順2', async () => {
      await page.goto(`${server.url}/#/settings`);
      await page.getByRole('textbox', { name: 'Widget mode' }).click();
      await page.getByRole('option', { name: 'Theme preview' }).click();
      await expect.poll(() => JSON.parse(readFileSync(join(dataDir, 'settings.json'), 'utf8')).widget?.mode).toBe('theme');

      await page.goto(`${server.url}/#/widget`);
      await expect(page.getByRole('img', { name: 'Desktop widget theme preview' })).toBeVisible();
    });

    await test.step('手順3', async () => {
      await server.stop();
      server = await startServer(dataDir, 34183, shortIntervals);
      await page.goto(`${server.url}/#/settings`);
      await expect(page.getByRole('switch', { name: 'Show desktop widget' })).toHaveAttribute('aria-checked', 'true');
      await expect(page.getByRole('textbox', { name: 'Widget mode' })).toHaveValue('Theme preview');
    });

    await test.step('受け入れ条件', async () => {
      const saved = JSON.parse(readFileSync(join(dataDir, 'settings.json'), 'utf8'));
      expect(saved.widget).toEqual({ enabled: true, mode: 'theme' });
    });
  } finally {
    await server.stop();
    await hub.close();
    rmSync(dataDir, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
  }
});
