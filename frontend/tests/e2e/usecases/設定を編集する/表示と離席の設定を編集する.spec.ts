import { test, expect } from '@playwright/test';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { saveLargeDisplayFixture, startServer } from '../../support/server';
import { localHome } from '../../support/local';

// The server build has no task tray. Opening the page stands in for opening the window, and stopping the
// process for Exit. A key is saved with the value the page sends, so the saved file is read for it.
test('USB Display で Cycle・Cycle time・Away time を Save なしで保存する', async ({ page, context }) => {
  test.setTimeout(120_000);
  const dataDir = mkdtempSync(join(tmpdir(), 'turzx-settings-e2e-'));
  const displayID = saveLargeDisplayFixture(dataDir);
  const { home, env } = localHome();
  let server = await startServer(dataDir, 34152, env);
  const cycle = () => page.getByRole('switch', { name: 'Cycle' });
  const time = () => page.getByRole('textbox', { name: 'Cycle time' });
  const away = () => page.getByRole('textbox', { name: 'Away time' });
  // The output fixture is saved; the setting values are still their defaults.
  const file = () => { try { return JSON.parse(readFileSync(join(dataDir, 'settings.json'), 'utf8')); } catch { return {}; } };
  const enter = async (input: ReturnType<typeof time>, value: string) => { await input.fill(value); await input.press('Enter'); };
  const leave = async (input: ReturnType<typeof time>, value: string) => { await input.fill(value); await input.blur(); };
  try {
    await test.step('開始条件', async () => {
      await page.goto(server.url);
      await expect(page.getByRole('navigation', { name: 'Menu' })).toBeVisible();
    });
    await test.step('手順1', async () => {
      await expect(page.getByRole('navigation', { name: 'Menu' }).getByRole('link')).toHaveText(['Dashboard', 'USB Display', 'Desktop Widget', 'Connection', 'Notifications', 'General']);
      const preview = page.getByRole('heading', { name: 'Preview' });
      await page.getByRole('button', { name: 'Device', exact: true }).click();
      await expect(page.getByRole('textbox', { name: 'Output device' })).toBeVisible();
      await expect(preview).toBeVisible();
      const style = page.getByRole('button', { name: 'Style', exact: true });
      await style.press('Enter');
      await expect(style).toHaveAttribute('aria-pressed', 'true');
      await expect(page.getByRole('button', { name: 'Add style' })).toBeVisible();
      await expect(page.getByRole('group', { name: 'Compatible styles' })).toBeVisible();
      await expect(preview).toBeVisible();
      await page.getByRole('button', { name: 'Content', exact: true }).click();
      await expect(preview).toBeVisible();
      await expect(page.getByRole('heading', { name: 'Usage Limits' })).toBeVisible();
      await expect(page.getByRole('heading', { name: 'Content' })).toBeVisible();
      await expect(cycle()).toHaveAttribute('aria-checked', 'false');
      await expect(time()).toHaveValue('10 s');
      await expect(time()).toBeDisabled();
      await expect(away()).toHaveCount(0);
      const sw = (await cycle().boundingBox())!;
      const t = (await time().boundingBox())!;
      expect(t.y).toBeGreaterThan(sw.y);
      const limits = (await page.getByRole('heading', { name: 'Usage Limits' }).boundingBox())!;
      expect(limits.y).toBeGreaterThan(t.y);
      expect(await time().evaluate(e => getComputedStyle(e).textAlign)).toBe('right');
      await page.getByRole('button', { name: 'Screen protection', exact: true }).click();
      await expect(away()).toHaveValue('10 min');
      await expect(cycle()).toHaveCount(0);
      expect(await away().evaluate(e => getComputedStyle(e).textAlign)).toBe('right');
      await page.getByRole('button', { name: 'Content', exact: true }).click();
      await expect(page.getByRole('button', { name: 'Save' })).toHaveCount(0);
    });
    await test.step('手順2', async () => {
      // Turning Cycle on or off saves at once, with no message.
      await cycle().click();
      await expect(cycle()).toHaveAttribute('aria-checked', 'true');
      await expect.poll(() => file().cycle).toBe(true);
      await expect(time()).toBeEditable();
      await expect(page.getByText('Saved.')).toHaveCount(0);
      await cycle().click();
      await expect(cycle()).toHaveAttribute('aria-checked', 'false');
      await expect.poll(() => file().cycle ?? false).toBe(false);
    });
    await test.step('手順3', async () => {
      await cycle().click();
      // 5 to 3600 is saved at once; anything else is not saved and the saved value is shown again.
      await enter(time(), '5');
      await expect.poll(() => file().cycleSeconds).toBe(5);
      await expect(time()).toHaveValue('5 s');
      await cycle().click();
      await expect(cycle()).toHaveAttribute('aria-checked', 'false');
      await expect(time()).toBeDisabled();
      await expect(time()).toHaveValue('5 s');
      await cycle().click();
      await expect(time()).toBeEditable();
      await expect(time()).toHaveValue('5 s');
      await enter(time(), '4');
      await expect(time()).toHaveValue('5 s');
      await leave(time(), '3601');
      await expect(time()).toHaveValue('5 s');
      expect(file().cycleSeconds).toBe(5);
    });
    await test.step('手順4', async () => {
      await cycle().click();
      await page.getByRole('button', { name: 'Screen protection', exact: true }).click();
      // 1 to 240 is saved at once; anything else is not saved and the saved value is shown again.
      await enter(away(), '2');
      await expect.poll(() => file().awayMinutes).toBe(2);
      await expect(away()).toHaveValue('2 min');
      await enter(away(), '0');
      await expect(away()).toHaveValue('2 min');
      await leave(away(), '241');
      await expect(away()).toHaveValue('2 min');
      expect(file().awayMinutes).toBe(2);
    });
    await test.step('手順5', async () => {
      // The saved values are shown again after another page and after a restart.
      await page.getByRole('link', { name: 'Connection' }).click();
      await page.getByRole('link', { name: 'USB Display' }).click();
      await page.getByRole('button', { name: 'Content', exact: true }).click();
      await expect(time()).toHaveValue('5 s');
      await expect(time()).toBeDisabled();
      await page.getByRole('button', { name: 'Screen protection', exact: true }).click();
      await expect(away()).toHaveValue('2 min');
      await page.close();
      await server.stop();
      server = await startServer(dataDir, 34152, env);
      page = await context.newPage();
      await page.goto(server.url);
      await page.getByRole('button', { name: 'Content', exact: true }).click();
      await expect(cycle()).toHaveAttribute('aria-checked', 'false');
      await expect(time()).toHaveValue('5 s');
      await expect(time()).toBeDisabled();
      await page.getByRole('button', { name: 'Screen protection', exact: true }).click();
      await expect(away()).toHaveValue('2 min');
    });
    await test.step('受け入れ条件', async () => {
      await page.setViewportSize({ width: 640, height: 850 });
      const preview = (await page.getByRole('heading', { name: 'Preview' }).boundingBox())!;
      const editor = (await page.getByRole('region', { name: 'Screen protection' }).boundingBox())!;
      expect(editor.y).toBeGreaterThan(preview.y);
      expect(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth)).toBe(false);
      await page.getByRole('button', { name: 'Style', exact: true }).click();
      await expect(page.locator('button.choose[aria-pressed="true"] strong')).toBeVisible();
      await expect(page.getByRole('switch', { name: 'Cycle' })).toHaveCount(0);
      await expect(page.getByRole('textbox', { name: 'Cycle time' })).toHaveCount(0);
      await expect(page.getByRole('textbox', { name: 'Away time' })).toHaveCount(0);
      // Saving them leaves the other saved values as they were.
      const saved = file();
      expect(saved.source).toBe('Local');
      expect(saved.displayID).toBe(displayID);
      expect(saved.limitStyle ?? 'Gauges').toBe('Gauges');
      expect(saved.hiddenLimits ?? []).toEqual([]);
    });
  } finally {
    await page.close().catch(() => undefined);
    await server.stop();
    rmSync(dataDir, { recursive: true, force: true, maxRetries: 5 });
    rmSync(home, { recursive: true, force: true, maxRetries: 5 });
  }
});
