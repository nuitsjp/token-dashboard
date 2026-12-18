import { expect, test, type Page } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import { once } from 'node:events';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { buildDesktop, launchBackground, native, seedBackground, service } from '../../support/background';
import { powershell } from '../../support/desktop';
import { push, subscribe } from '../../support/hub-link';
import { type Agent, freePort, ingest, read, startAgent, stopAgent } from '../../support/networkUpdate';

test.use({ trace: 'off' }); // This test deliberately destroys and recreates the CDP target.

const root = resolve(import.meta.dirname, '../../../../..');
const today = new Intl.DateTimeFormat('sv-SE').format(new Date());
const json = (file: string) => JSON.parse(readFileSync(file, 'utf8'));

test('このPCの常駐方式を切り替える @background', async () => {
  test.skip(process.env.BACKGROUND_E2E !== '1', 'Uses the Windows service manager. Run node scripts/run.mjs test:background');
  test.setTimeout(7 * 60_000);
  const id = 'io.github.nuitsjp.token-dashboard.e2e-' + randomUUID();
  const dir = join(process.env.ProgramData!, id);
  const installed = join(process.env.ProgramFiles!, 'Token Dashboard', 'Service');
  expect(service(id)).toBeUndefined();
  expect(existsSync(installed)).toBe(false);
  expect(existsSync(dir)).toBe(false);

  const work = mkdtempSync(join(tmpdir(), 'td-background-'));
  const listen = '127.0.0.1:' + await freePort();
  const hub = 'http://' + listen;
  const config = join(dir, 'tokscale');
  const saved = () => json(join(dir, 'settings.json'));
  const node = (base: string, name = 'desktop-pc') => {
    const path = join(base, 'hub', 'nodes', name + '.json');
    return existsSync(path) ? json(path) : undefined;
  };
  function record(input: number, remaining: number) {
    writeFileSync(join(config, 'graph.json'), JSON.stringify({
      summary: { clients: ['claude'] }, contributions: [{ date: today, tokenBreakdown: { input } }],
    }));
    writeFileSync(join(config, 'usage.json'), JSON.stringify([
      { provider: 'Claude', email: 'test@example.com', metrics: [{ label: '5h', remaining_percent: remaining }] },
    ]));
  }
  let parent: Agent | undefined;
  let app: Awaited<ReturnType<typeof launchBackground>> | undefined;
  let page: Page;
  let widget: Page;
  const showWidget = () => page.getByRole('switch', { name: 'Show desktop widget' });
  const remaining = () => node(dir)?.limits?.providers[0]?.windows[0]?.remainingPercent;
  const mode = (name: string) => page.getByRole('radio', { name, exact: true });
  const upstream = (name?: string) => node(join(parent!.dir, 'data'), name);
  const transfer = async (label: 'Windows service' | 'System tray') => {
    await Promise.all([
      expect(status()).toHaveText('Switching...'),
      expect(mode('Windows service')).toBeDisabled(),
      expect(mode('System tray')).toBeDisabled(),
      mode(label).click(),
    ]);
  };
  const status = () => page.getByRole('region', { name: 'Background operation' }).getByRole('status');
  const openSettings = async () => {
    await page.getByRole('link', { name: 'General' }).click();
    await expect(status()).toHaveText('Running', { timeout: 20_000 });
  };

  try {
    const exe = buildDesktop(work, id);
    await test.step('分岐条件', async () => {
      // Let the application create its own protected folder before seeding it.
      app = await launchBackground(exe);
      page = await app.attach();
      await app.exit('Exit');
      expect(powershell(`[IO.Directory]::GetAccessControl('${dir}').AreAccessRulesProtected`)).toBe('True');
      parent = await startAgent(work, join(root, 'bin', 'token-dashboard-agent.exe'), 'parent');
      seedBackground(dir, id, listen, { hubIngestToken: ingest, hubReadToken: read, upstreamUrl: parent.url, upstreamToken: ingest });
      mkdirSync(config, { recursive: true });
      writeFileSync(join(config, 'operator.txt'), powershell('[Console]::OutputEncoding=[Text.UTF8Encoding]::new($false); [Environment]::GetFolderPath("UserProfile")'));
      record(110, 89);
      app = await launchBackground(exe);
      page = await app.attach();
      await openSettings();
    });
    const initial = saved();
    const identity = { displayID: initial.displayID, limitStyle: initial.limitStyle, roles: initial.roles };
    expect(initial.rolesSecrets).toBeTruthy();
    expect(JSON.stringify(initial)).not.toContain(ingest);
    await test.step('手順1', async () => {
      await expect.poll(remaining, { timeout: 20_000 }).toBe(89);
      await expect(mode('System tray')).toBeChecked();
      await expect(mode('Windows service')).not.toBeChecked();
      await expect.poll(() => upstream()?.days[today]?.tokens.input, { timeout: 20_000 }).toBe(110);
    });

    await test.step('手順2', async () => {
      await transfer('Windows service');
    });
    let servicePID: number;
    await test.step('手順3', async () => {
      await expect(status()).toHaveText('Running', { timeout: 120_000 });
      await expect(mode('Windows service')).toBeChecked();
      const current = service(id)!;
      expect(current).toMatchObject({ state: 'Running', auto: 'Auto', account: 'LocalSystem' });
      servicePID = current.pid;
      expect(servicePID).toBeGreaterThan(0);
      expect(saved()).toMatchObject(identity);
      const subscription = subscribe(hub, read);
      try {
        const { payload } = await subscription.nextEvent(0);
        expect(payload.hubId).toBe('desktop-hub');
        expect(payload.nodes.find(n => n.nodeId === 'desktop-pc')?.days[today].tokens.input).toBe(110);
      } finally {
        subscription.close();
      }
    });
    await test.step('手順4', async () => {
      await page.getByRole('link', { name: 'Desktop Widget' }).click();
      await showWidget().click();
      widget = await app!.widget(page);
      await expect(showWidget()).toHaveAttribute('aria-checked', 'true');
      native(app!.pid, 'Close main');
      await expect.poll(() => page.isClosed()).toBe(true);
      await expect(widget.getByRole('button', { name: 'Close widget' })).toBeVisible();
    });
    await test.step('手順5', async () => {
      await widget.getByRole('button', { name: 'Close widget' }).click();
      await app!.closed();
      expect(saved().widget.enabled).toBe(false);
    });
    await test.step('手順6', async () => {
      // Exercise the service with no desktop process, without signing the user out of Windows.
      await app!.exit('Exit desktop app');
      const limitsAt = node(dir).limitsUpdatedAt;
      expect(limitsAt).toBeTruthy();
      record(271, 42);
      const now = new Date().toISOString();
      expect(await push(hub, ingest, { nodes: [{
        nodeId: 'peer', nodeName: 'Peer', updatedAt: now, lastSeenAt: now, days: { [today]: { tokens: { input: 23 } } },
      }] })).toBe('accepted');
      await expect.poll(() => upstream('peer')?.days[today].tokens.input, { timeout: 20_000 }).toBe(23);
      expect(upstream('peer').via).toEqual(['desktop-hub']);
      await expect.poll(() => upstream()?.days[today].tokens.input, { timeout: 65_000 }).toBe(271);
      expect(node(dir).limitsUpdatedAt).toBe(limitsAt);
      expect(remaining()).toBe(89);
      expect(existsSync(join(config, 'unexpected-system-command'))).toBe(false);
      expect(service(id)?.pid).toBe(servicePID);
    });
    await test.step('手順7', async () => {
      app = await launchBackground(exe, false);
      native(app.pid, 'Click');
      page = await app.attach();
      expect(page.context().pages().some(p => p.url().endsWith('/#/widget'))).toBe(false);
      await expect(page.getByLabel('All-time usage')).toContainText('294 tokens', { timeout: 20_000 });
      await page.getByRole('link', { name: 'Desktop Widget' }).click();
      await expect(showWidget()).toHaveAttribute('aria-checked', 'false');
      await openSettings();
      await expect(mode('Windows service')).toBeChecked();
      await expect.poll(remaining, { timeout: 20_000 }).toBe(42);
      expect(service(id)?.pid).toBe(servicePID);
    });
    await test.step('手順8', async () => {
      await transfer('System tray');
      await expect(status()).toHaveText('Running', { timeout: 120_000 });
      await expect(mode('System tray')).toBeChecked();
      expect(service(id)).toBeUndefined();
      expect(existsSync(installed)).toBe(false);
      expect(saved()).toMatchObject(identity);
      expect(node(dir, 'peer').days[today].tokens.input).toBe(23);
    });
    await test.step('手順9', async () => {
      await page.getByRole('link', { name: 'Desktop Widget' }).click();
      await page.getByRole('textbox', { name: 'Widget mode' }).click();
      await page.getByRole('option', { name: 'Theme preview' }).click();
      await expect.poll(() => saved().widget.mode).toBe('theme');
      await showWidget().click();
      widget = await app!.widget(page);
      await expect(widget.getByRole('img', { name: 'Desktop widget theme preview' })).toBeVisible();
      await widget.getByRole('button', { name: 'Close widget' }).click();
      await expect(showWidget()).toHaveAttribute('aria-checked', 'false');
      native(app!.pid, 'Close main');
      await app!.closed();
      record(432, 42);
      await expect.poll(() => upstream()?.days[today].tokens.input, { timeout: 65_000 }).toBe(432);
    });
    await test.step('手順10', async () => {
      native(app!.pid, 'Open');
      page = await app!.attach();
      await expect(page.getByLabel('All-time usage')).toContainText('455 tokens', { timeout: 20_000 });
      native(app!.pid, 'Mini mode');
      widget = await app!.widget(page);
      await expect(widget.getByRole('img', { name: 'Desktop widget theme preview' })).toBeVisible();
      await page.getByRole('link', { name: 'Desktop Widget' }).click();
      await expect(showWidget()).toHaveAttribute('aria-checked', 'true');
    });
    await test.step('受け入れ条件', async () => {
      await page.getByRole('link', { name: 'Desktop Widget' }).click();
      await expect(page.getByRole('textbox', { name: 'Widget mode' })).toHaveValue('Theme preview');
      await expect(showWidget()).toHaveAttribute('aria-checked', 'true');
      await page.getByRole('link', { name: 'Connection' }).click();
      await expect(page.getByText('Last send succeeded')).toBeVisible({ timeout: 20_000 });
      await expect(page.getByRole('region', { name: 'Background operation' })).toHaveCount(0);
      await expect(mode('Windows service')).toHaveCount(0);
      await app!.exit('Exit');
      await expect.poll(() => fetch(hub + '/healthz').then(() => true, () => false)).toBe(false);
    });

  } finally {
    if (app?.child.exitCode === null && app.child.signalCode === null) {
      const exited = once(app.child, 'exit');
      app.child.kill();
      await exited;
    }
    if (parent) stopAgent(parent);
    // Only remove this run's registration, even when an assertion failed.
    if (service(id)) execFileSync(join(work, 'token-dashboard.exe'), ['--uninstall-service'], { windowsHide: true, timeout: 120_000 });
    expect(service(id)).toBeUndefined();
    rmSync(dir, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
    rmSync(work, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
  }
});
