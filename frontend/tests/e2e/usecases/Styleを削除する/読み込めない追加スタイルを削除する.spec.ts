import { expect, test, type Page } from '@playwright/test';
import { chmodSync, copyFileSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, unlinkSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import type { ImportDraft } from '../../../../bindings/token-monitor-turzx/internal/styles/models';
import { localHome } from '../../support/local';
import { saveLargeDisplayFixture, startServer } from '../../support/server';

const theme = resolve(import.meta.dirname, '../../../../../themes/gauges');

function writeStyle(dir: string, id: string, name: string, version = 2) {
  mkdirSync(dir, { recursive: true });
  const manifest = JSON.parse(readFileSync(join(theme, 'theme.json'), 'utf8'));
  writeFileSync(join(dir, 'theme.json'), JSON.stringify({ ...manifest, id, name, formatVersion: version }));
  copyFileSync(join(theme, manifest.template), join(dir, manifest.template));
  copyFileSync(join(theme, manifest.stylesheet), join(dir, manifest.stylesheet));
}

async function stylesCall<T>(page: Page, method: string, args: unknown[]) {
  return page.evaluate(async ({ method, args }) => {
    const response = await fetch('/wails/runtime', { method: 'POST',
      headers: { 'Content-Type': 'application/json', 'x-wails-client-id': 'unavailable-styles-e2e' },
      body: JSON.stringify({ object: 0, method: 0, args: {
        'call-id': crypto.randomUUID(), methodName: `token-monitor-turzx/internal/styles.Service.${method}`, args,
      } }),
    });
    const body = await response.text();
    if (!response.ok) throw Error(body);
    return (body ? JSON.parse(body) : undefined) as T;
  }, { method, args });
}

test('読み込めない追加スタイルを削除する', async ({ page }) => {
  test.setTimeout(90_000);
  const work = mkdtempSync(join(tmpdir(), 'turzx-unavailable-styles-e2e-'));
  const { home, env } = localHome();
  const data = join(work, 'data');
  const store = join(data, 'styles');
  const legacy = join(store, 'legacy');
  const malformed = join(store, 'unreadable');
  const missing = join(store, 'missing');
  const healthy = join(store, 'healthy');
  const incoming = join(store, '.incoming');
  const settingsFile = join(data, 'settings.json');
  const card = (name: string) => page.getByRole('article', { name, exact: true });
  const dialog = page.getByRole('dialog', { name: 'Delete this style?' });
  const deleteLegacy = card('Legacy Gauges').getByRole('button', { name: 'Delete Legacy Gauges', exact: true });
  let server: Awaited<ReturnType<typeof startServer>> | undefined;
  let saved: string;

  try {
    await test.step('分岐条件', async () => {
      writeStyle(legacy, 'legacy', 'Legacy Gauges', 1);
      mkdirSync(malformed);
      writeFileSync(join(malformed, 'theme.json'), '{');
      writeStyle(missing, 'missing', 'Missing Template');
      unlinkSync(join(missing, 'template.svg.tmpl'));
      writeStyle(healthy, 'healthy', 'Healthy Style');
      writeFileSync(settingsFile, JSON.stringify({ source: 'Local', limitStyle: 'legacy', cycleSeconds: 37 }));
      saveLargeDisplayFixture(data);
      chmodSync(settingsFile, 0o444);
      try {
        server = await startServer(data, 34163, env);
        await page.goto(server.url);
        // Read-only recovery retries the file replacement while settings and previews wait for the lock.
        await expect(page.getByRole('alert')).toContainText('The selected style could not be loaded. Could not switch to the default style.', { timeout: 20_000 });
        await expect(page.getByRole('button', {name:'Gauges',exact:true})).toBeEnabled();
        await page.getByRole('button', { name: 'Style', exact: true }).click();
        await expect(deleteLegacy).toBeDisabled();
        await expect(card('Legacy Gauges').getByText('In use')).toBeVisible();
        await expect(card('Healthy Style').getByRole('img')).toBeVisible({ timeout: 20_000 });
        expect(JSON.parse(readFileSync(settingsFile, 'utf8')).limitStyle).toBe('legacy');
      } finally {
        chmodSync(settingsFile, 0o600);
      }
      await expect.poll(() => JSON.parse(readFileSync(settingsFile, 'utf8')).limitStyle).toBe('gauges');
      saved = readFileSync(settingsFile, 'utf8');
    });
    await test.step('手順1', async () => {
      for (const name of ['Legacy Gauges', 'Missing Template', 'unreadable']) {
        await expect(card(name).getByText('Style unavailable', { exact: true })).toBeVisible();
        await expect(card(name).getByRole('img')).toHaveCount(0);
        await expect(card(name).getByRole('button', { name: `Delete ${name}`, exact: true })).toBeEnabled();
      }
      await expect(card('Healthy Style').getByRole('img')).toBeVisible();
      const names = await page.getByRole('article').evaluateAll(cards => cards.map(card => card.getAttribute('aria-label')));
      expect(names.filter(name => !name?.includes('3.5')).slice(-4)).toEqual(['Healthy Style', 'Legacy Gauges', 'Missing Template', 'unreadable']);
    });
    await test.step('手順2', async () => {
      await deleteLegacy.click();
      await expect(dialog).toContainText('Legacy Gauges');
      await expect(dialog.getByRole('button', { name: 'Delete', exact: true })).toBeVisible();
      await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
      await expect(card('Legacy Gauges')).toBeVisible();
      expect(existsSync(legacy)).toBe(true);
    });
    await test.step('手順3', async () => {
      await deleteLegacy.click();
      // A file at the staging path makes the real filesystem delete fail before the move.
      writeFileSync(incoming, '');
      try {
        await dialog.getByRole('button', { name: 'Delete', exact: true }).click();
        await expect(page.getByRole('alert', { name: 'DELETE' })).toContainText('Could not delete the style.');
        await expect(card('Legacy Gauges')).toBeVisible();
        expect(existsSync(legacy)).toBe(true);
      } finally { unlinkSync(incoming); }
      await deleteLegacy.click();
      await dialog.getByRole('button', { name: 'Delete', exact: true }).click();
      await expect(card('Legacy Gauges')).toHaveCount(0);
      expect(existsSync(legacy)).toBe(false);
    });
    await test.step('受け入れ条件', async () => {
      await expect(card('Missing Template')).toBeVisible();
      await expect(card('unreadable')).toBeVisible();
      await expect(card('Gauges').getByText('In use', { exact: true })).toBeVisible();
      expect(readFileSync(settingsFile, 'utf8')).toBe(saved);
      await page.getByRole('link', { name: 'USB Display', exact: true }).click();
      const style = page.locator('button.choose[aria-pressed="true"] strong');
      await expect(style).toHaveText('Gauges');
      await page.getByRole('button', { name: 'Style', exact: true }).click();
      for (const name of ['Legacy Gauges', 'Missing Template', 'unreadable']) {
        await expect(page.getByRole('group', { name: 'Compatible styles' }).getByRole('button').and(page.getByRole('button',{name,exact:true}))).toHaveCount(0);
      }
      await expect(page.getByRole('button', { name: 'Healthy Style', exact: true })).toBeVisible();
      await page.keyboard.press('Escape');

      // Folder picking is native. Invoke the same import service with a repaired source folder.
      const source = join(work, 'repaired');
      writeStyle(source, 'legacy', 'Repaired Gauges');
      const draft = await stylesCall<ImportDraft>(page, 'BeginImport', [source, []]);
      expect(draft.id).toBe('legacy');
      await stylesCall(page, 'FinishImport', [draft.token]);
      await page.getByRole('button', { name: 'Style', exact: true }).click();
      await expect(card('Repaired Gauges').getByRole('img')).toBeVisible();
      expect(readFileSync(settingsFile, 'utf8')).toBe(saved);

      // A copy can become unreadable while Styles is already open.
      await page.getByRole('link', { name: 'USB Display', exact: true }).click();
      await page.getByRole('button', { name: 'Style', exact: true }).click();
      await page.getByRole('button', { name: 'Healthy Style', exact: true }).click();
      await expect(style).toHaveText('Healthy Style');
      await page.getByRole('button', { name: 'Style', exact: true }).click();
      await expect(card('Healthy Style').getByText('In use')).toBeVisible();
      // In use is optimistic. Remove the file only after the style is committed.
      await expect(page.getByRole('button', { name: 'Healthy Style', exact: true })).toBeEnabled();
      expect(JSON.parse(readFileSync(settingsFile, 'utf8')).limitStyle).toBe('healthy');
      unlinkSync(join(healthy, 'style.css'));
      await expect(card('Healthy Style').getByText('Style unavailable', { exact: true })).toBeVisible({ timeout: 20_000 });
      await expect(card('Healthy Style').getByRole('img')).toHaveCount(0);
      await expect(card('Gauges').getByText('In use')).toBeVisible();
    });
  } finally {
    await server?.stop();
    rmSync(work, { recursive: true, force: true, maxRetries: 5 });
    rmSync(home, { recursive: true, force: true, maxRetries: 5 });
  }
});
