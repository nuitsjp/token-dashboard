import { test, expect } from '@playwright/test';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { startServer } from '../../support/server';

// The server build has no task tray. Opening the page stands in for opening the
// window from the tray, and stopping the process stands in for Exit.
test('保存した接続先と表示先を、再起動後も復元する', async ({ page }) => {
  const dataDir = mkdtempSync(join(tmpdir(), 'turzx-settings-e2e-'));
  let server = await startServer(dataDir, 34116);
  const hubURL = page.getByLabel('Hub URL');
  const token = page.getByLabel('Read token', { exact: true });
  const usageTokens = page.locator('label').filter({ hasText: /^(Read|Send) token/ });
  const send = page.getByLabel('Send token', { exact: true });
  const details = page.getByText('Connection details', { exact: true });
  const device = page.getByRole('textbox', { name: 'Output device' });
  const open = async (name: 'Display' | 'Connection') => {
    await page.getByRole('link', { name }).click();
    if (name === 'Display') await page.getByRole('button', { name: 'Device', exact: true }).click();
  };
  try {
    await test.step('分岐条件', async () => {
      await page.goto(server.url);
      await open('Connection');
      await page.getByRole('switch', { name: 'Usage upload', exact: true }).click();
    });
    await test.step('手順1', async () => {
      await expect(page.getByRole('heading', { name: 'Connection settings' })).toBeVisible();
      await expect(hubURL).toHaveValue('');
      await expect(usageTokens.getByText('Not set', { exact: true })).toHaveCount(2);
      await expect(token).toHaveValue('');
      await open('Display');
      await expect(page.getByRole('heading', { name: 'Display settings' })).toBeVisible();
      await expect(device).toHaveValue('Automatic');
    });
    await test.step('手順2', async () => {
      await open('Connection');
      await hubURL.fill('https://hub.example.com/');
      await send.fill('e2e-ingest');
      await token.fill('e2e-secret-token');
      await expect(page.getByText('Saved.')).toHaveCount(0);
    });
    await test.step('手順3', async () => {
      await page.getByRole('button', { name: 'Save' }).click();
      await expect(page.getByText('Saved.')).toBeVisible();
      await expect(token).toHaveValue('');
      await expect(usageTokens.getByText('Set', { exact: true })).toHaveCount(2);
      await details.click();
      await expect(hubURL).toHaveValue('https://hub.example.com');
    });
    await test.step('手順4', async () => {
      await open('Display');
      await device.click();
      await page.getByRole('option', { name: 'Automatic' }).click();
      await expect(device).toHaveValue('Automatic');
      // The Display page has no Save button, and a saved choice shows no message.
      await expect(page.getByRole('button', { name: 'Save' })).toHaveCount(0);
      await expect(page.getByText('Saved.')).toHaveCount(0);
    });
    await test.step('手順5', async () => {
      await server.stop();
      server = await startServer(dataDir, 34116);
      await page.goto(server.url);
      await open('Connection');
      await details.click();
      await expect(hubURL).toHaveValue('https://hub.example.com');
      await expect(usageTokens.getByText('Set', { exact: true })).toHaveCount(2);
      await open('Display');
      await expect(device).toHaveValue('Automatic');
    });
    await test.step('受け入れ条件', async () => {
      const saved = readFileSync(join(dataDir, 'settings.json'), 'utf8');
      expect(saved).not.toContain('hub.example.com');
      expect(saved).not.toContain('e2e-secret-token');
      // Two pages in a side menu. Input is kept across pages. A choice on Display saves at once and does not save the Connection input.
      await expect(page.getByRole('link', { name: 'USB Display' })).toBeVisible();
      await expect(page.getByRole('link', { name: 'Connection' })).toBeVisible();
      await open('Connection');
      await details.click();
      await hubURL.fill('http://127.0.0.1:9999');
      await open('Display');
      await open('Connection');
      await details.click();
      await expect(hubURL).toHaveValue('http://127.0.0.1:9999');
      await open('Display');
      await device.click();
      await page.getByRole('option', { name: 'Automatic' }).click();
      await page.reload();
      await open('Connection');
      await details.click();
      await expect(hubURL).toHaveValue('https://hub.example.com');
      // Changing the destination requires credentials for the new host.
      await hubURL.fill('http://127.0.0.1:8080');
      await token.fill('new-read');
      await send.fill('new-send');
      await page.getByRole('button', { name: 'Save' }).click();
      await expect(page.getByText('Saved.')).toBeVisible();
      await expect(usageTokens.getByText('Set', { exact: true })).toHaveCount(2);
      // Only http(s)://host[:port] is accepted.
      await hubURL.fill('https://hub.example.com/api');
      await page.getByRole('button', { name: 'Save' }).click();
      await expect(page.getByText('Enter an http:// or https:// URL with a host and an optional port.')).toBeVisible();
      await page.reload();
      await details.click();
      await expect(hubURL).toHaveValue('http://127.0.0.1:8080');
      await expect(page.getByRole('heading', { name: 'Connection settings' })).toBeVisible();
      await page.getByRole('switch', { name: 'Hub', exact: true }).click();
      await page.getByText('Advanced settings', { exact: true }).click();
      await expect(page.getByLabel('Node name')).toBeVisible();
      await page.getByLabel('Hub name').fill('work-hub-e2e');
      await page.getByLabel('Listen address').fill('127.0.0.1:0');
      await page.getByLabel('Hub ingest token').fill('ingest-secret-e2e');
      await page.getByLabel('Hub read token').fill('read-secret-e2e');
      await hubURL.fill('http://127.0.0.1:17321');
      await token.fill('upstream-read-e2e');
      await page.getByLabel('Send token').fill('upstream-secret-e2e');
      await page.getByRole('button', { name: 'Save' }).click();
      await expect(page.getByText('Saved.')).toBeVisible();
      await page.reload();
      await open('Connection');
      await page.getByText('Advanced settings', { exact: true }).click();
      await details.click();
      await expect(page.getByRole('switch', { name: 'Hub', exact: true })).toHaveAttribute('aria-checked', 'true');
      await expect(page.getByLabel('Hub name')).toHaveValue('work-hub-e2e');
      await expect(page.getByRole('switch', { name: 'Usage upload', exact: true })).toHaveAttribute('aria-checked', 'true');
      await expect(page.getByLabel('Hub URL')).toHaveValue('http://127.0.0.1:17321');
      const savedRoles = readFileSync(join(dataDir, 'settings.json'), 'utf8');
      expect(savedRoles).not.toContain('ingest-secret-e2e');
      expect(savedRoles).not.toContain('read-secret-e2e');
      expect(savedRoles).not.toContain('upstream-secret-e2e');
      await open('Display');
      await expect(page.getByRole('heading', { name: 'Output' })).toBeVisible();
    });
  } finally {
    await server.stop();
    rmSync(dataDir, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
  }
});
