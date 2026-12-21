import { test, expect } from '@playwright/test';
import { randomUUID } from 'node:crypto';
import { rmSync } from 'node:fs';
import { join } from 'node:path';
import { localHome } from '../../support/local';
import { startServer } from '../../support/server';

test('選択した IP に別の端末から接続し、保存前に権限を確認する', async ({ page }) => {
  test.setTimeout(60_000);
  const { home, env } = localHome();
  const host = await startServer(join(home, 'host'), 34174, env);
  const device = await startServer(join(home, 'device'), 34175, env);
  const send = randomUUID();
  const read = randomUUID();
  const choice = page.getByLabel('Connection address');
  const save = page.getByRole('button', { name: 'Save', exact: true });
  const input = page.getByPlaceholder('Paste a connection string');
  const probe = page.getByRole('button', { name: 'Test connection' });
  let address = '';
  let version = '';
  try {
    await test.step('分岐条件', async () => {
      await page.goto(host.url + '/#/connection');
      await expect(page.getByRole('switch', { name: 'Hub', exact: true })).not.toBeChecked();
    });
    await test.step('手順1', async () => {
      await page.getByRole('switch', { name: 'Hub', exact: true }).click();
      await expect(page.getByLabel('Private')).toBeChecked();
      await expect(page.getByLabel('Public')).not.toBeChecked();
      await expect(page.getByLabel('Domain')).not.toBeChecked();
      await page.getByLabel('Node name').fill('Home-Mini');
      await page.getByLabel('Listen address').fill('0.0.0.0:34176');
      await page.getByText('Advanced settings', { exact: true }).click();
      await page.getByLabel('Hub ingest token', { exact: true }).fill(send);
      await page.getByLabel('Hub read token', { exact: true }).fill(read);
    });
    await test.step('手順2', async () => {
      await page.getByLabel('Domain').check();
      await save.click();
      await expect(page.getByText('Listening', { exact: true })).toBeVisible({ timeout: 15000 });
      await expect(page.getByText('Firewall · Unavailable')).toBeVisible();
      version = await page.locator('[data-kind="pc"]').getByText(/^v\d/).innerText({ timeout: 5000 });
    });
    await test.step('手順3', async () => {
      await expect(choice.locator('option:checked')).toContainText('Hostname');
      address = await choice.locator('option').evaluateAll(options =>
        options.map(option => (option as HTMLOptionElement).value).find(url => /^http:\/\/\d+\.\d+\.\d+\.\d+:34176$/.test(url)) ?? '');
      expect(address).not.toBe('');
    });
    await test.step('手順4', async () => {
      await choice.selectOption(address);
      await expect(page.getByText(address, { exact: true })).toBeVisible();
      await page.getByText('Upload only', { exact: true }).click();
      await expect(page.getByLabel('Listen address')).toHaveValue('0.0.0.0:34176');
      await expect(page.getByText('Unsaved changes')).toHaveCount(0);
      await page.getByText('Upload & display', { exact: true }).click();
    });
    await test.step('手順5', async () => {
      await page.getByRole('button', { name: 'Copy connection string' }).click();
      await expect(page.getByText('Copied. Paste on the new device.')).toBeVisible();
    });
    // The server has no desktop clipboard. Recreate the invitation with the test credentials.
    const invite = (token: string) => 'td:' + new URLSearchParams({ hub: address, send: token, read });
    await test.step('手順6', async () => {
      await page.goto(device.url + '/#/connection');
      await page.getByRole('switch', { name: 'Usage upload' }).click();
      await page.getByText('+ Connect to a Hub').click();
      await input.fill(invite('invalid'));
      await expect(input).toHaveAttribute('type', 'password');
      await expect(page.getByText(address, { exact: true })).toBeVisible();
      await expect(page.getByText('Upload & display', { exact: true })).toBeVisible();
    });
    await test.step('手順7', async () => {
      await probe.click();
      await expect(page.getByText(/Authentication failed|Insufficient permissions/)).toBeVisible();
      await input.fill(invite(send));
      await expect(page.getByText(/Authentication failed|Insufficient permissions/)).toHaveCount(0);
      await probe.click();
      await expect(page.getByText('Connected', { exact: true })).toBeVisible();
      await expect(page.getByText('Unsaved changes')).toBeVisible();
    });
    await test.step('手順8', async () => {
      await page.getByRole('button', { name: 'Connect', exact: true }).click();
      await save.click();
      await expect(page.getByText('Receiving from Hub')).toBeVisible({ timeout: 15000 });
    });
    await test.step('受け入れ条件', async () => {
      await page.getByRole('switch', { name: 'Hub', exact: true }).click();
      await page.getByLabel('Listen address').fill('127.0.0.1:34177');
      await page.getByText('This Hub', { exact: true }).click();
      await save.click();
      await expect(page.getByText('Showing Hub data', { exact: true })).toBeVisible({ timeout: 15000 });
      const upstream = page.locator('[data-kind="hub"]');
      await expect(upstream).toContainText('Home-Mini');
      await expect(upstream.getByText(version, { exact: true })).toBeVisible();
      await expect(upstream).not.toContainText('Collector');
      await expect(page.locator('body')).not.toContainText(send);
      await expect(page.locator('body')).not.toContainText(read);
      await page.goto(host.url + '/#/connection');
      await expect(page.getByLabel('Domain')).toBeChecked();
      await expect(page.getByLabel('Public')).not.toBeChecked();
    });
  } finally {
    await device.stop();
    await host.stop();
    rmSync(home, { recursive: true, force: true, maxRetries: 10 });
  }
});
