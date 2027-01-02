import { expect, test, type Page } from '@playwright/test';
import { randomUUID } from 'node:crypto';
import { once } from 'node:events';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { buildDesktop, launchBackground, native } from '../../support/background';
import { powershell } from '../../support/desktop';

test.use({ trace: 'off' }); // This test deliberately destroys and recreates the CDP target.

test('メイン画面を開いて畳む', async () => {
  test.skip(process.platform !== 'win32', 'The widget and the main window are native Windows windows');
  test.setTimeout(4 * 60_000);
  const id = 'io.github.nuitsjp.token-dashboard.e2e-' + randomUUID();
  const dir = join(process.env.ProgramData!, id);
  const work = mkdtempSync(join(tmpdir(), 'td-widget-'));
  const enabled = () => JSON.parse(readFileSync(join(dir, 'settings.json'), 'utf8')).widget.enabled;
  let app: Awaited<ReturnType<typeof launchBackground>> | undefined;
  let page: Page;
  const rect = (name: 'Widget rect' | 'Main rect') => {
    const [left, top, right, bottom] = JSON.parse(native(app!.pid, name)) as number[];
    return { left, top, right, bottom, width: right - left, height: bottom - top };
  };
  const column = () => page.getByLabel('Desktop widget', { exact: true });
  const columnWidth = () => column().evaluate(el => el.getBoundingClientRect().width);
  const route = () => page.evaluate(() => location.hash);
  const collapse = async () => {
    await page.getByRole('button', { name: 'Collapse' }).click();
    await app!.widget(true);
  };

  try {
    const exe = buildDesktop(work, id, 'widget');
    await test.step('分岐条件', async () => {
      app = await launchBackground(exe, false);
      native(app.pid, 'Mini mode');
      await app.widget(true);
      await app.closed();
    });
    const home = rect('Widget rect');
    await test.step('手順1', async () => {
      native(app!.pid, 'Open dashboard');
      page = await app!.attach();
      await app!.widget(false); // The widget hides when the window has its full size.
      await expect(column()).toBeVisible();
      const main = rect('Main rect');
      // The widget starts at the right edge of the screen, so the window grows to the left
      // and stays inside the work area, which can be smaller than its usual size.
      const work = JSON.parse(powershell('Add-Type -AssemblyName System.Windows.Forms; [Windows.Forms.Screen]::PrimaryScreen.WorkingArea | Select-Object Left,Bottom | ConvertTo-Json')) as { Left: number; Bottom: number };
      expect(main.left).toBe(Math.max(work.Left, home.right - main.width));
      expect(main.top).toBe(Math.min(home.top, work.Bottom - main.height));
      expect(main.left).toBeLessThan(home.left);
    });
    await test.step('手順2', async () => {
      const width = await columnWidth();
      await page.getByRole('link', { name: 'General' }).click();
      native(app!.pid, 'Move main');
      await expect.poll(() => page.evaluate(() => document.documentElement.clientHeight)).toBeLessThanOrEqual(600);
      expect(await columnWidth()).toBe(width);
      await expect(page.getByRole('region', { name: 'Background operation' })).toBeVisible();
    });
    const moved = rect('Main rect');
    await test.step('手順3', async () => {
      await collapse();
      // The window was moved to the left, so the widget goes to its left end.
      await expect.poll(() => rect('Widget rect')).toEqual({
        left: moved.left, top: moved.top, right: moved.left + home.width, bottom: moved.top + home.height, width: home.width, height: home.height,
      });
      expect(page.isClosed()).toBe(false);
    });
    await test.step('手順4', async () => {
      native(app!.pid, 'Open dashboard');
      await app!.widget(false);
      expect(await route()).toBe('#/general');
      expect(rect('Main rect')).toEqual(moved);
    });
    await test.step('手順5', async () => {
      native(app!.pid, 'Close main');
      await app!.closed();
      await app!.widget(false);
      expect(enabled()).toBe(true);
    });
    await test.step('手順6', async () => {
      native(app!.pid, 'Open');
      page = await app!.attach();
      await app!.widget(false);
      await expect(column()).toBeVisible();
      expect(await route()).toBe('#/dashboard');
    });
    await test.step('受け入れ条件', async () => {
      // Without the setting, collapsing still shows the widget and leaves the setting off.
      await page.getByRole('link', { name: 'Desktop Widget' }).click();
      const setting = page.getByRole('switch', { name: 'Show desktop widget' });
      await setting.click();
      await expect(setting).toHaveAttribute('aria-checked', 'false');
      await expect(setting).toBeEnabled(); // The switch moves first and is disabled until the setting is saved.
      await collapse();
      expect(enabled()).toBe(false);
      native(app!.pid, 'Close widget');
      await app!.widget(false);
      await app!.closed();
      expect(enabled()).toBe(false);
      native(app!.pid, 'Open');
      page = await app!.attach();
      expect(await route()).toBe('#/dashboard');
      await app!.widget(false);

      // The widget is on the screen before the window has finished shrinking, and closes the same way then.
      await page.getByRole('link', { name: 'General' }).click();
      await app!.closeWidgetOnSight();
      await page.getByRole('button', { name: 'Collapse' }).click();
      await app!.closed();
      native(app!.pid, 'Open');
      page = await app!.attach();
      expect(await route()).toBe('#/dashboard');
      await app!.exit('Exit');
    });
  } finally {
    if (app?.child.exitCode === null && app.child.signalCode === null) {
      const exited = once(app.child, 'exit');
      app.child.kill();
      await exited;
    }
    rmSync(dir, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
    rmSync(work, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
  }
});
