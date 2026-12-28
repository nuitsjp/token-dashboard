import { expect, test } from '@playwright/test';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { ingest, read, pushUsage, wailsCall } from '../../support/connection';
import { startHub } from '../../support/hub';
import { localHome } from '../../support/local';
import { startServer } from '../../support/server';

test('全Deviceの接続構成を確認する', async ({ page, context }) => {
  test.setTimeout(100_000);
  const dataDir = mkdtempSync(join(tmpdir(), 'td-network-'));
  const { home, env } = localHome();
  const hub = await startHub();
  const server = await startServer(dataDir, 34196, env);
  const widget = await context.newPage();
  const map = page.getByRole('group', { name: 'Device network' });
  const cards = map.locator('[data-kind]');
  const pc = map.getByRole('button', { name: 'Edit this PC' });
  const display = page.getByRole('switch', { name: 'Display', exact: true });
  const save = page.getByRole('button', { name: 'Save', exact: true });
  const zoom = page.getByRole('group', { name: 'Network zoom' });
  const period = page.getByLabel('Token period');
  const date = new Intl.DateTimeFormat('sv-SE');
  const now = new Date();
  const first = date.format(new Date(now.getFullYear(), now.getMonth(), 1));
  const previous = date.format(new Date(now.getFullYear(), now.getMonth(), 0));
  const today = date.format(now);
  const month = today === first ? 100 : 120;
  function snapshot(input: number) {
    const { roles } = JSON.parse(readFileSync(join(dataDir, 'settings.json'), 'utf8'));
    const now = new Date();
    const iso = now.toISOString();
    const limits = { providers: [{ provider: 'claude', planLabel: 'Max',
      windows: [{ kind: 'session', label: '5-hour', showMeter: true, remainingPercent: 68, usedPercent: 32 }] }] };
    hub.sendV1('snapshot', {
      hubId: 'test-hub', generatedAt: iso, limits,
      nodes: [roles.nodeId, 'laptop', 'desktop'].map(nodeId => ({
        schemaVersion: 1, nodeId, nodeName: nodeId, updatedAt: iso, lastSeenAt: iso,
        displaySource: 'parent', days: {
          [previous]: { tokens: { input: 50 } },
          [first]: { tokens: { input: 20 } },
          [today]: { tokens: { input } },
        }, limitsUpdatedAt: iso, limits,
      })),
    });
  }
  try {
    await test.step('分岐条件', async () => {
      await page.setViewportSize({ width: 1314, height: 840 });
      await page.goto(server.url + '/#/connection');
      await page.getByRole('switch', { name: 'Usage upload' }).click();
      await page.getByLabel('Hub URL').fill(hub.url);
      await page.getByLabel('Send token', { exact: true }).fill('e2e-send');
      await page.getByLabel('Read token', { exact: true }).fill('e2e-read');
      await save.click();
      await expect.poll(hub.streams).toBe(1);
      snapshot(100);
      await widget.setViewportSize({ width: 296, height: 432 });
      await widget.goto(server.url + '/#/widget');
      await expect(widget.getByText('68%', { exact: true })).toBeVisible();
    });
    await test.step('手順1', async () => {
      await expect(page.getByRole('complementary', { name: 'This PC' })).toBeVisible();
      await expect(cards).toHaveCount(4);
      for (const card of await cards.all()) await expect(card).toBeInViewport({ ratio: 1 });
    });
    await test.step('手順2', async () => {
      await expect(period.getByRole('radio', { name: 'DAY' })).toBeChecked();
      for (const [label, tokens] of [['MONTH', month], ['TOTAL', month + 50], ['DAY', 100]] as const) {
        await period.getByText(label, { exact: true }).click();
        await expect(period.getByRole('radio', { name: label })).toBeChecked();
        await expect(map.locator('[data-role="Hub"] strong')).toHaveText(String(tokens * 3));
        await expect(map.locator('[data-role="Display"] strong')).toHaveText(Array(3).fill(String(tokens * 3)));
        await expect(map.locator('[data-kind="device"] [data-role="Collector"] strong')).toHaveText([String(tokens), String(tokens)]);
      }
      await expect(pc).toContainText('Collector');
      await expect(pc.locator('[data-role="Display"]')).toContainText('300');
      await expect(map.locator('path[marker-start][marker-end]')).toHaveCount(3);
      await expect(page.getByText('Receiving from Hub')).toBeVisible();
    });
    await test.step('手順3', async () => {
      const initial = await zoom.innerText();
      await zoom.getByRole('button', { name: 'Zoom in' }).click();
      await expect.poll(() => zoom.innerText()).not.toBe(initial);
    });
    await test.step('手順4', async () => {
      const bounds = (await map.boundingBox())!;
      const before = (await pc.boundingBox())!;
      await page.mouse.move(bounds.x + 20, bounds.y + 20);
      await page.mouse.down();
      await page.mouse.move(bounds.x + 65, bounds.y + 45);
      await page.mouse.up();
      const after = (await pc.boundingBox())!;
      expect(after.x - before.x).toBeCloseTo(45);
      expect(after.y - before.y).toBeCloseTo(25);
      await period.getByText('TOTAL').click();
      expect(await pc.boundingBox()).toEqual(after);
      snapshot(200);
      await expect(pc.locator('[data-role="Display"] strong')).toHaveText(String((month + 150) * 3));
      await period.getByText('DAY').click();
      await expect(pc.locator('[data-role="Display"]')).toContainText('600');
      expect(await pc.boundingBox()).toEqual(after);
    });
    await test.step('手順5', async () => {
      await zoom.getByRole('button', { name: 'Fit' }).click();
      for (const card of await cards.all()) await expect(card).toBeInViewport({ ratio: 1 });
    });
    await test.step('手順6', async () => {
      const before = await map.boundingBox();
      const scale = await zoom.innerText();
      for (const kind of ['hub', 'device']) {
        await map.locator('[data-kind="' + kind + '"]').first().getByRole('button', { name: /^Inspect / }).click();
        const panel = page.getByRole('complementary', { name: 'Remote device' });
        await expect(panel.getByText('Unsupported', { exact: true })).toBeVisible();
        if (kind === 'hub') await expect(panel).toContainText('This PC → Usage upload');
        expect(await map.boundingBox()).toEqual(before);
        expect(await zoom.innerText()).toBe(scale);
        await panel.getByRole('button', { name: 'Back to this PC' }).click();
        await expect(display).toBeChecked();
      }
    });
    await test.step('手順7', async () => {
      const servers: Awaited<ReturnType<typeof startServer>>[] = [];
      const top = 'http://127.0.0.1:34551';
      const relay = 'http://127.0.0.1:34552';
      async function connect(name: string, port: number, parent = '', listen = '') {
        const app = await startServer(join(dataDir, name), port, env);
        servers.push(app);
        const { roles } = await wailsCall<{ roles: { nodeId: string; hubId: string } }>(
          app.url, 'token-monitor-turzx/internal/settings.Service.Get');
        await wailsCall(app.url, 'token-monitor-turzx/internal/settings.Service.Save', [{
          source: parent ? 'Hub' : 'Local', url: parent, token: parent ? read : '', limitStyle: 'gauges',
          roles: { ...roles, nodeName: name, collectorEnabled: true, collectLimits: false,
            hubEnabled: !!listen, hubListen: listen || '127.0.0.1:17321',
            hubIngestToken: listen ? ingest : '', hubReadToken: listen ? read : '',
            upstreamEnabled: !!parent, upstreamUrl: parent, upstreamToken: parent ? ingest : '', displayEnabled: true },
        }]);
        return { name, url: app.url, nodeId: roles.nodeId };
      }
      const viewer = await context.newPage();
      try {
        const root = await connect('Top', 34541, '', new URL(top).host);
        const middle = await connect('Relay', 34542, top, new URL(relay).host);
        const left = await connect('Left', 34543, relay);
        const right = await connect('Right', 34544, top);
        for (const [device, parent, input] of [[left, relay, 100], [right, top, 200]] as const) {
          await pushUsage(parent, [{ schemaVersion: 1, nodeId: device.nodeId, nodeName: device.name,
            displaySource: 'parent', updatedAt: new Date().toISOString(), days: { [today]: { tokens: { input } } } }]);
        }
        const network = viewer.getByRole('group', { name: 'Device network' });
        const positions = () => network.locator('[data-kind]').evaluateAll(nodes =>
          nodes.map(n => [n.querySelector('b')?.textContent, n.getAttribute('style')]));
        let reference;
        for (const device of [root, middle, left, right]) {
          await viewer.goto(device.url + '/#/connection');
          await expect(network.locator('[data-kind]')).toHaveCount(4);
          await expect(network.locator('[data-kind="pc"] b')).toHaveText(device.name);
          await expect(viewer.locator('aside h3')).toHaveText(device.name);
          await expect(network.locator('path[marker-start][marker-end]')).toHaveCount(3);
          await expect(network.locator('[data-role="Hub"] strong')).toHaveText(['100', '300']);
          await expect(network.locator('[data-role="Display"] strong')).toHaveText(['100', '300', '300', '300']);
          reference ??= await positions();
          expect(await positions()).toEqual(reference);
          if (device === left || device === right) {
            const other = device === left ? right : left;
            await network.getByRole('button', { name: 'Edit ' + other.name, exact: true }).click();
            await expect(viewer.getByLabel('Node name', { exact: true })).toHaveValue(other.name);
          }
        }
      } finally {
        await viewer.close();
        await Promise.all(servers.map(app => app.stop()));
      }
    });
    await test.step('受け入れ条件', async () => {
      await display.click();
      await expect(page.getByRole('dialog')).toHaveCount(0);
      await expect(save).toHaveCount(0);
      await expect.poll(hub.streams).toBe(0);
      await expect(cards).toHaveCount(2);
      await expect(page.getByText('Last send succeeded')).toBeVisible();
      await expect(page.getByText('Display off', { exact: true })).toBeVisible();
      expect(hub.streams()).toBe(0);
      await expect(widget.getByText('Display off', { exact: true })).toBeVisible();
      await expect(widget.getByRole('main')).toContainText('Connection');
      await expect(widget.getByLabel('Desktop widget')).not.toContainText(/waiting|No usage limits reported|68%/);
      const tray = await context.newPage();
      await tray.goto(server.url + '/#/popover');
      await expect(tray.getByLabel('Tray quick summary')).toContainText('Display off');
      await expect(tray.getByLabel('Tray quick summary')).toContainText('Connection');
      await tray.close();
      await page.getByRole('link', { name: 'Dashboard' }).click();
      await expect(page.getByText(/Display is off on this PC/)).toBeVisible();
      await page.getByRole('link', { name: 'USB Display', exact: true }).click();
      await expect(page.getByText(/Display is off on this PC\. In Connection/)).toBeVisible();
      await page.getByRole('link', { name: 'Usage Limits' }).click();
      await expect(page.getByText(/Display is off on this PC\. In Connection/)).toBeVisible();
      await page.getByRole('link', { name: 'Connection' }).click();
      await expect(display).not.toBeChecked();
      await display.click();
      await expect(page.getByRole('dialog')).toHaveCount(0);
      await expect.poll(hub.streams).toBe(1);
      snapshot(300);
      await expect(cards).toHaveCount(4);
      for (const card of await cards.all()) await expect(card).toBeInViewport({ ratio: 1 });
      await expect(pc.locator('[data-role="Display"]')).toContainText('900');
      await expect(widget.getByText('68%', { exact: true })).toBeVisible();
      await page.setViewportSize({ width: 1920, height: 900 });
      for (const name of ['Notifications', 'General', 'Connection']) {
        await page.getByRole('link', { name, exact: true }).click();
        const heading = page.getByRole('heading', { name: name === 'Connection' ? 'Connection settings' : name, exact: true });
        await expect(heading).toBeVisible();
        const nav = (await page.getByRole('navigation').boundingBox())!;
        const panel = name === 'Connection' ? page.getByRole('region', { name: 'Connection settings' }) : heading.locator('..');
        await expect.poll(() => panel.boundingBox()).toEqual({ x: nav.x + nav.width, y: nav.y, width: 1920 - nav.x - nav.width, height: nav.height });
      }
    });
  } finally {
    await server.stop();
    await hub.close();
    for (const dir of [dataDir, home]) rmSync(dir, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
  }
});
