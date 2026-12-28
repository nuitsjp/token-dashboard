import { test, expect } from '@playwright/test';
import { randomUUID } from 'node:crypto';
import { mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { localHome } from '../../support/local';
import { startServer } from '../../support/server';

test('選択した IP に別の端末から接続し、保存前に権限を確認する', async ({ page }) => {
  test.setTimeout(60_000);
  const { home, env } = localHome();
  // Each Hub starts immediately on enable. Keep both away from the user's default port.
  for (const [dir, hubListen] of [['host', '0.0.0.0:34178'], ['device', '127.0.0.1:34179']]) {
    mkdirSync(join(home, dir));
    writeFileSync(join(home, dir, 'settings.json'), JSON.stringify({ roles: { hubListen } }));
  }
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
  const hostRoles = () => JSON.parse(readFileSync(join(home, 'host', 'settings.json'), 'utf8')).roles;
  try {
    await test.step('分岐条件', async () => {
      await page.goto(host.url + '/#/connection');
      await expect(page.getByRole('switch', { name: 'Hub', exact: true })).not.toBeChecked();
    });
    await test.step('手順1', async () => {
      await page.getByRole('switch', { name: 'Hub', exact: true }).click();
      await expect(page.getByText('Listening', { exact: true })).toBeVisible({ timeout: 15000 });
      await expect(page.getByLabel('Listen address')).toHaveValue('0.0.0.0:34178');
      await expect(page.getByText('Windows Firewall', { exact: true })).toBeVisible();
      await expect(page.getByText('Invite another device')).toBeVisible();
      expect(hostRoles().hubEnabled).toBe(true);
      await expect(page.getByLabel('Private')).toBeChecked();
      await expect(page.getByLabel('Public')).not.toBeChecked();
      await expect(page.getByLabel('Domain')).not.toBeChecked();
    });
    await test.step('手順2', async () => {
      await page.getByLabel('Domain').click();
      await expect.poll(() => hostRoles().firewallProfiles).toBe(3);
      await page.getByLabel('Node name').fill('Home-Mini');
      await page.getByLabel('Node name').press('Enter');
      await expect.poll(() => hostRoles().nodeName).toBe('Home-Mini');
      await page.getByLabel('Listen address').fill('0.0.0.0:34176');
      await page.getByText('Advanced settings', { exact: true }).click();
      await page.getByLabel('Hub ingest token', { exact: true }).fill(send);
      await page.getByLabel('Hub read token', { exact: true }).fill(read);
      await expect(page.getByText('Save changes before inviting a device.')).toBeVisible();
      await save.click();
      await expect(save).toHaveCount(0);
      await expect.poll(() => fetch('http://127.0.0.1:34176/healthz').then(r => r.ok, () => false)).toBe(true);
      await expect(page.getByText('Listening', { exact: true })).toBeVisible({ timeout: 15000 });
      await expect(page.getByText('Firewall · Unavailable')).toBeVisible();
      version = await page.locator('[data-kind="pc"]').getByText(/^v\d/).innerText({ timeout: 5000 });
    });
    await test.step('手順3', async () => {
      await expect(choice.locator('option:checked')).toContainText('Hostname');
      address = await choice.locator('option').evaluateAll(options =>
        options.map(option => (option as HTMLOptionElement).value).find(url => /^http:\/\/\d+\.\d+\.\d+\.\d+:34176$/.test(url)) ?? '');
      expect(address).not.toBe('');
      await choice.selectOption(address);
      await expect(page.getByText(address, { exact: true })).toBeVisible();
      await page.getByText('Upload only', { exact: true }).click();
      await expect(page.getByLabel('Listen address')).toHaveValue('0.0.0.0:34176');
      await expect(page.getByText('Unsaved changes')).toHaveCount(0);
      await page.getByText('Upload & display', { exact: true }).click();
    });
    await test.step('手順4', async () => {
      await page.getByRole('button', { name: 'Copy connection string' }).click();
      await expect(page.getByText('Copied. Paste on the new device.')).toBeVisible();
    });
    // The server has no desktop clipboard. Recreate the invitation with the test credentials.
    const invite = (token: string) => 'td:' + new URLSearchParams({ hub: address, send: token, read });
    await test.step('手順5', async () => {
      await page.goto(device.url + '/#/connection');
      await page.getByRole('switch', { name: 'Usage upload' }).click();
      await page.getByText('+ Connect to a Hub').click();
      await input.fill(invite('invalid'));
      await expect(input).toHaveAttribute('type', 'password');
      await expect(page.getByText(address, { exact: true })).toBeVisible();
      await expect(page.getByText('Upload & display', { exact: true })).toBeVisible();
    });
    await test.step('手順6', async () => {
      await probe.click();
      await expect(page.getByText(/Authentication failed|Insufficient permissions/)).toBeVisible();
      await input.fill(invite(send));
      await expect(page.getByText(/Authentication failed|Insufficient permissions/)).toHaveCount(0);
      await probe.click();
      await expect(page.getByText('Connected', { exact: true })).toBeVisible();
      await expect(save).toHaveCount(0);
    });
    await test.step('手順7', async () => {
      await page.getByRole('button', { name: 'Connect', exact: true }).click();
      await expect(save).toHaveCount(0);
      await expect(page.getByText('Receiving from Hub')).toBeVisible({ timeout: 15000 });
    });
    await test.step('受け入れ条件', async () => {
      await page.getByRole('switch', { name: 'Hub', exact: true }).click();
      await page.getByLabel('Listen address').fill('127.0.0.1:34177');
      await save.click();
      await expect(save).toHaveCount(0);
      await page.getByText('This Hub', { exact: true }).click();
      await expect(page.getByText('Showing Hub data', { exact: true })).toBeVisible({ timeout: 15000 });
      const upstream = page.locator('[data-kind="hub"]');
      await expect(upstream).toContainText('Home-Mini');
      await expect(upstream.getByText(version, { exact: true })).toBeVisible();
      await expect(upstream).toContainText('Collector');
      // Enabling this PC's Hub must not leave its former Collector card behind.
      await expect(page.getByRole('group', { name: 'Device network' }).locator('[data-kind]')).toHaveCount(2);
      await expect(page.locator('body')).not.toContainText(send);
      await expect(page.locator('body')).not.toContainText(read);
      await page.getByText('Upstream Hub', { exact: true }).click();
      await expect(page.getByText('Receiving from Hub')).toBeVisible({ timeout: 15000 });
      await page.goto(host.url + '/#/connection');
      await expect(page.getByLabel('Domain')).toBeChecked();
      await expect(page.getByLabel('Public')).not.toBeChecked();
      await page.getByRole('switch', { name: 'Hub', exact: true }).click();
      const dialog = page.getByRole('dialog');
      await dialog.getByRole('button', { name: 'Cancel' }).click();
      expect(hostRoles().hubEnabled).toBe(true);
      await page.getByRole('switch', { name: 'Hub', exact: true }).click();
      await dialog.getByRole('button', { name: 'Stop Hub' }).click();
      await expect.poll(() => !!hostRoles().hubEnabled).toBe(false);
      await expect.poll(() => fetch('http://127.0.0.1:34176/healthz').then(r => r.ok, () => false)).toBe(false);
    });
  } finally {
    await device.stop();
    await host.stop();
    rmSync(home, { recursive: true, force: true, maxRetries: 10 });
  }
});
