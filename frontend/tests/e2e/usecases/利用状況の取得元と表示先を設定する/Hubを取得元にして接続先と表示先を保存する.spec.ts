import { test, expect } from '@playwright/test';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { startHub } from '../../support/hub';
import { startServer } from '../../support/server';

// The server build has no task tray. Opening the page stands in for opening the
// window from the tray, and stopping the process stands in for Exit.
test('保存した接続先と表示先を、再起動後も復元する', async ({ page }) => {
  const dataDir = mkdtempSync(join(tmpdir(), 'turzx-settings-e2e-'));
  test.setTimeout(90_000);
  const hub = await startHub();
  writeFileSync(join(dataDir, 'settings.json'), JSON.stringify({ roles: { hubListen: '127.0.0.1:34180' } }));
  let server = await startServer(dataDir, 34116);
  const hubURL = page.getByLabel('Hub URL');
  const token = page.getByLabel('Read token', { exact: true });
  const usageTokens = page.locator('label').filter({ hasText: /^(Read|Send) token/ });
  const send = page.getByLabel('Send token', { exact: true });
  const details = page.getByText('Connection details', { exact: true });
  const device = page.getByRole('textbox', { name: 'Output device' });
  const open = async (name: 'Display' | 'Connection') => {
    await page.getByRole('link', { name }).click();
  };
  const file = () => readFileSync(join(dataDir, 'settings.json'), 'utf8');
  const config = () => JSON.parse(file());
  const upload = page.getByRole('switch', { name: 'Usage upload' });
  const save = page.getByRole('button', { name: 'Save', exact: true });
  const cancel = page.getByRole('button', { name: 'Cancel', exact: true });
  const badges = usageTokens.getByText('Set', { exact: true });
  try {
    await test.step('分岐条件', async () => {
      await page.goto(server.url);
      await open('Connection');
      await expect(page.getByRole('switch', { name: 'Collector', exact: true })).toBeChecked();
    });
    await test.step('手順1', async () => {
      await upload.click();
      await expect(page.getByText('+ Connect to a Hub')).toBeVisible();
      for (const input of [hubURL, send, token]) await expect(input).toHaveValue('');
      await expect(usageTokens.getByText('Not set', { exact: true })).toHaveCount(2);
      await expect(save).toBeVisible();
      await expect(cancel).toBeVisible();
    });
    await test.step('手順2', async () => {
      await send.fill('e2e-ingest');
      await token.fill('e2e-secret-token');
      await hubURL.fill(hub.url + '/');
      await expect(send).toHaveValue('e2e-ingest');
      await expect(token).toHaveValue('e2e-secret-token');
      await save.click();
      await expect(details).toBeVisible();
      await expect.poll(hub.streams).toBe(1);
      await details.click();
      await expect(send).toHaveValue('');
      await expect(token).toHaveValue('');
      await expect(badges).toHaveCount(2);
      await expect(hubURL).toHaveValue(hub.url);
      await expect(save).toHaveCount(0);
      await expect(page.getByText('Saved.')).toHaveCount(0);
    });
    await test.step('手順3', async () => {
      await open('Display');
      await device.click();
      await page.getByRole('option', { name: 'Automatic' }).click();
      await expect(device).toHaveValue('Automatic');
      await expect(save).toHaveCount(0);
    });
    await test.step('手順4', async () => {
      await server.stop();
      await expect.poll(hub.streams).toBe(0);
      server = await startServer(dataDir, 34116);
      await page.goto(server.url);
      await open('Connection');
      await details.click();
      await expect(hubURL).toHaveValue(hub.url);
      await expect(badges).toHaveCount(2);
      await expect.poll(hub.streams).toBe(1);
      await open('Display');
      await expect(device).toHaveValue('Automatic');
    });
    await test.step('手順5', async () => {
      await open('Connection');
      await upload.click();
      const dialog = page.getByRole('dialog');
      await expect(dialog).toContainText('disconnect from its parent Hub');
      await dialog.getByRole('button', { name: 'Cancel' }).click();
      expect(hub.streams()).toBe(1);
      expect(config().roles.upstreamEnabled).toBe(true);
      await upload.click();
      await dialog.getByRole('button', { name: 'Disconnect' }).click();
      await expect(upload).not.toBeChecked();
      await expect.poll(hub.streams).toBe(0);
      expect(config().source).toBe('Local');
      expect(config().roles.upstreamEnabled).toBeFalsy();
    });
    await test.step('受け入れ条件', async () => {
      await upload.click();
      await expect.poll(hub.streams).toBe(1);
      await expect(save).toHaveCount(0);
      expect(config().source).toBe('Hub');
      await details.click();
      await hubURL.fill('http://127.0.0.1:9999');
      await open('Display');
      await device.click();
      await page.getByRole('option', { name: 'Automatic' }).click();
      await open('Connection');
      await details.click();
      await expect(hubURL).toHaveValue(hub.url);
      await hubURL.fill('https://hub.example.com/api');
      await send.fill('other-send');
      await token.fill('other-read');
      await save.click();
      await expect(page.getByText('Enter an http:// or https:// URL with a host and an optional port.')).toBeVisible();
      await expect(send).toHaveValue('other-send');
      await cancel.click();
      await expect(hubURL).toHaveValue(hub.url);
      await expect(token).toHaveValue('');
      await expect(save).toHaveCount(0);
      await page.getByRole('switch', { name: 'Hub', exact: true }).click();
      await page.getByText('Advanced settings', { exact: true }).click();
      const name = page.getByLabel('Hub name');
      await name.fill('work-hub-e2e');
      await name.blur();
      await expect.poll(() => config().roles.hubName).toBe('work-hub-e2e');
      await page.getByLabel('Listen address').fill('127.0.0.1:0');
      await page.getByLabel('Hub ingest token').fill('ingest-secret-e2e');
      await page.getByLabel('Hub read token').fill('read-secret-e2e');
      await save.click();
      await expect(save).toHaveCount(0);
      await page.reload();
      await page.getByText('Advanced settings', { exact: true }).click();
      await expect(name).toHaveValue('work-hub-e2e');
      await expect(page.getByLabel('Listen address')).toHaveValue('127.0.0.1:0');
      await details.click();
      await expect(hubURL).toHaveValue(hub.url);
      await expect(badges).toHaveCount(2);
      for (const secret of [hub.url, 'e2e-ingest', 'e2e-secret-token', 'ingest-secret-e2e', 'read-secret-e2e']) {
        expect(file()).not.toContain(secret);
      }
    });
  } finally {
    await server.stop();
    await hub.close();
    rmSync(dataDir, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
  }
});
