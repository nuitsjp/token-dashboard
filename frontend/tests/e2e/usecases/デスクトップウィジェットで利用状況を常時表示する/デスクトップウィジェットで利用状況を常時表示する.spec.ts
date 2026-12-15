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
      await page.getByRole('switch', { name: 'Usage upload', exact: true }).click();
      await page.getByRole('textbox', { name: 'Hub URL' }).fill(hub.url);
      await page.getByLabel('Send token', { exact: true }).fill('e2e-ingest');
      await page.getByLabel('Read token').fill('widget-read-token');
      await page.getByRole('button', { name: 'Save' }).click();
      await expect(page.getByText('Saved.')).toBeVisible();
      await expect.poll(() => hub.streams()).toBe(1);
      pushUsage();
    });

    await test.step('手順1', async () => {
      await page.getByRole('link', { name: 'Settings' }).click();
      const sw = page.getByRole('switch', { name: 'Show desktop widget' });
      await expect(sw).toHaveAttribute('aria-checked', 'false');
      const mini = page.getByRole('button', { name: 'Mini mode' });
      await expect(mini).toHaveAttribute('aria-pressed', 'false');
      await mini.click();
      await expect(sw).toHaveAttribute('aria-checked', 'true');
      await expect(mini).toHaveAttribute('aria-pressed', 'true');
      await expect.poll(() => JSON.parse(readFileSync(join(dataDir, 'settings.json'), 'utf8')).widget?.enabled).toBe(true);

      await page.goto(`${server.url}/#/widget`);
      await page.setViewportSize({ width: 296, height: 432 });
      await expect(page.getByRole('navigation', { name: 'Menu' })).toHaveCount(0);
      const widget = page.getByLabel('Desktop widget', { exact: true });
      await expect(widget).toContainText('$0.95');
      await expect(widget).toContainText('68%');
      await expect(widget.getByText('68%', { exact: true })).toBeInViewport({ ratio: 1 });
      expect(await widget.evaluate(el => el.getBoundingClientRect().height)).toBe(432);
      for (const [view, value] of [['Usage', '$0.95'], ['Limits', '68%'], ['Devices', 'Test Node']]) {
        await page.getByRole('combobox', { name: 'Widget view' }).selectOption(view.toLowerCase());
        await expect(page.getByRole('main')).toContainText(value);
        await expect(page.getByRole('main').getByText(value, { exact: true })).toBeInViewport({ ratio: 1 });
        if (view === 'Limits') {
          const color = await page.getByRole('main').getByText('68%', { exact: true }).evaluate(el => {
            const style = getComputedStyle(el);
            return { foreground: style.color, background: style.backgroundColor };
          });
          expect(color.foreground).not.toBe(color.background);
        }
        await expect.poll(() => JSON.parse(readFileSync(join(dataDir, 'settings.json'), 'utf8')).widget?.view).toBe(view.toLowerCase());
        expect(await page.evaluate(() => [document.documentElement.scrollWidth, document.documentElement.scrollHeight])).toEqual([296, 432]);
      }
      await page.reload();
      await expect(page.getByRole('combobox', { name: 'Widget view' })).toHaveValue('devices');
      await page.setViewportSize({ width: 1280, height: 720 });
    });

    await test.step('手順2', async () => {
      await page.goto(`${server.url}/#/settings`);
      await page.getByRole('textbox', { name: 'Widget mode' }).click();
      await page.getByRole('option', { name: 'Theme preview' }).click();
      await expect.poll(() => JSON.parse(readFileSync(join(dataDir, 'settings.json'), 'utf8')).widget?.mode).toBe('theme');

      await page.goto(`${server.url}/#/widget`);
      await page.setViewportSize({ width: 344, height: 192 });
      await expect(page.getByRole('img', { name: 'Desktop widget theme preview' })).toBeVisible();
      expect(await page.evaluate(() => [document.documentElement.scrollWidth, document.documentElement.scrollHeight])).toEqual([344, 192]);
      await page.setViewportSize({ width: 1280, height: 720 });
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
      expect(saved.widget).toEqual({ enabled: true, mode: 'theme', view: 'devices' });
      await page.getByRole('switch', { name: 'Show desktop widget' }).click();
      await expect.poll(() => JSON.parse(readFileSync(join(dataDir, 'settings.json'), 'utf8')).widget?.enabled).toBe(false);
      await expect(page.getByRole('button', { name: 'Mini mode' })).toHaveAttribute('aria-pressed', 'false');
    });
  } finally {
    await server.stop();
    await hub.close();
    rmSync(dataDir, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
  }
});
