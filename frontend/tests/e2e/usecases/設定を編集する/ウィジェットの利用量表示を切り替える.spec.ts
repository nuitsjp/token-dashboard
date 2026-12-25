import { expect, test } from '@playwright/test';
import { mkdirSync, readFileSync, rmSync } from 'node:fs';
import { join } from 'node:path';
import { startHub } from '../../support/hub';
import { localHome } from '../../support/local';
import { saveLargeDisplayFixture, startServer } from '../../support/server';

test('ウィジェットの利用量表示を切り替える', async ({ page }) => {
  test.setTimeout(90_000);
  const { home, env } = localHome();
  const dataDir = join(home, 'data');
  mkdirSync(dataDir);
  saveLargeDisplayFixture(dataDir);
  const hub = await startHub();
  let server = await startServer(dataDir, 34267, env);
  const saved = () => JSON.parse(readFileSync(join(dataDir, 'settings.json'), 'utf8'));
  const check = (name: string) => page.getByRole('checkbox', { name, exact: true });
  const cursor = check('Cursor Pro');
  const codex = check('Codex Pro');
  const weekly = check('Codex Pro Weekly');
  const limits = page.getByLabel('Usage limits list');
  const window = (label: string, remainingPercent: number) =>
    ({ kind: label, label, remainingPercent, usedPercent: 100 - remainingPercent, showMeter: true });
  const publish = () => hub.send('snapshot', {
    periods: { today: { totalTokens: 64000, costUsd: 0.95 } },
    limits: { providers: [
      { provider: 'Cursor', planLabel: 'Pro', windows: [window('Monthly', 18)] },
      { provider: 'Codex', planLabel: 'Pro', windows: [window('5h', 70), window('Weekly', 40)] },
    ] },
  });
  try {
    await test.step('分岐条件', async () => {
      await page.goto(server.url);
      await page.getByRole('link', { name: 'Connection' }).click();
      await page.getByRole('switch', { name: 'Usage upload', exact: true }).click();
      await page.getByRole('textbox', { name: 'Hub URL' }).fill(hub.url);
      await page.getByLabel('Send token', { exact: true }).fill('e2e-ingest');
      await page.getByLabel('Read token').fill('widget-read-token');
      await page.getByRole('button', { name: 'Save' }).click();
      await expect.poll(() => hub.streams(), { timeout: 15_000 }).toBe(1);
      publish();
    });
    await test.step('手順1', async () => {
      await page.getByRole('link', { name: 'Usage Limits' }).click();
      await expect(cursor).toBeChecked({ timeout: 15_000 });
      await expect(weekly).toContainText('40%');
      await expect(weekly.locator('[data-level="warn"]')).toBeVisible();
    });
    await test.step('手順2', async () => {
      await cursor.click();
      await expect(cursor).not.toBeChecked();
      await expect(check('Cursor Pro Monthly')).not.toBeChecked();
      await expect(codex).toBeChecked();
    });
    await test.step('手順3', async () => {
      await weekly.click();
      await expect(codex).toHaveAttribute('aria-checked', 'mixed');
      await expect(check('Codex Pro 5h')).toBeChecked();
      await page.goto(server.url + '/#/widget');
      await expect(limits).toContainText('70%');
      await expect(limits).not.toContainText(/Cursor|Weekly/);
      await expect(page.getByRole('combobox', { name: 'Widget view' }).locator('option')).toHaveText(['Limits', 'Usage', 'Devices']);
    });
    await test.step('手順4', async () => {
      await server.stop();
      server = await startServer(dataDir, 34267, env);
      await expect.poll(() => hub.streams(), { timeout: 15_000 }).toBe(1);
      publish();
      await page.goto(server.url + '/#/usage-limits');
      await expect(codex).toHaveAttribute('aria-checked', 'mixed', { timeout: 15_000 });
      await expect(cursor).toHaveAttribute('aria-checked', 'false');
    });
    await test.step('受け入れ条件', async () => {
      await page.getByRole('link', { name: 'USB Display' }).click();
      await expect(cursor).toHaveCount(0);
      await page.getByRole('link', { name: 'General' }).click();
      await expect(weekly).toHaveCount(0);
      await page.getByRole('link', { name: 'Usage Limits' }).click();
      await codex.click();
      await expect(codex).toBeChecked();
      await cursor.click();
      await expect(cursor).toBeChecked();
      expect(saved().hiddenLimits).toBeUndefined();
      expect(saved().widgetHiddenLimits ?? []).toEqual([]);
      await page.goto(server.url + '/#/widget');
      await expect(limits).toContainText('Cursor');
      await expect(limits).toContainText('Weekly');
    });
  } finally {
    await server.stop();
    await hub.close();
    rmSync(home, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
  }
});
