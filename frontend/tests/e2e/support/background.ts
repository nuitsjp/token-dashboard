import { chromium, expect, type Page } from '@playwright/test';
import { execFileSync, spawn } from 'node:child_process';
import { once } from 'node:events';
import { copyFileSync, readFileSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { powershell } from './desktop';
import { freePort, hash } from './networkUpdate';

const root = resolve(import.meta.dirname, '../../../..');
const quote = (s: string) => "'" + s.replaceAll("'", "''") + "'";

// Both tests get a private singleton and ProgramData folder. Only the service
// test needs to use the actual TokenDashboard service name.
export function buildDesktop(work: string, id: string, mode: 'widget' | 'service') {
  const exe = join(work, 'token-dashboard.exe');
  const cli = join(work, 'tokscale.exe');
  const metadata = join(work, 'app.json');
  const overlay = join(work, 'overlay.json');
  writeFileSync(metadata, JSON.stringify({ id, name: 'Token Dashboard', version: '1.0.0' }));
  writeFileSync(overlay, JSON.stringify({ Replace: { [join(root, 'build', 'app.json')]: metadata } }));
  const options = { cwd: root, env: { ...process.env, CGO_ENABLED: '0' }, windowsHide: true };
  execFileSync('go', ['build', '-o', cli, join(import.meta.dirname, 'testdata', 'tokscale.go')], options);
  let flags = '-H windowsgui -X main.buildTokscaleSHA256=' + hash(cli);
  if (mode === 'widget') flags += ' -X token-monitor-turzx/internal/winservice.serviceName=' + id;
  execFileSync(process.execPath, ['scripts/build-webview.mjs', '-trimpath', '-overlay', overlay, '-ldflags', flags, '-o', exe, '.'], options);
  expect(readFileSync(exe).includes(Buffer.from(id)), 'isolated application ID').toBe(true);
  copyFileSync(join(root, 'native', 'resvg', 'target', 'release', 'resvg.dll'), join(work, 'resvg.dll'));
  return exe;
}

export function service(id: string) {
  const result = powershell(`
$ErrorActionPreference = 'Stop'
$s = Get-CimInstance Win32_Service -Filter "Name='TokenDashboard'"
if ($s) {
  if (!$s.PathName.Contains(${quote(id)})) { throw 'A different Token Dashboard service is installed' }
  @{ state=$s.State; auto=$s.StartMode; account=$s.StartName; pid=$s.ProcessId } | ConvertTo-Json -Compress
}`);
  return result ? JSON.parse(result) as { state: string; auto: string; account: string; pid: number } : undefined;
}

const script = (pid: number, action: string) => ['-NoProfile', '-NonInteractive', '-File', join(import.meta.dirname, 'background.ps1'), String(pid), action];

export function native(pid: number, action: 'Click' | 'Close main' | 'Has widget' | 'Close widget' | 'Open dashboard' | 'Widget rect' | 'Main rect' | 'Move main' | 'Open' | 'Mini mode' | 'Exit desktop app' | 'Exit') {
  return execFileSync('powershell.exe', script(pid, action), { encoding: 'utf8', windowsHide: true, timeout: 15_000 }).trim();
}

export async function launchBackground(exe: string, show = true) {
  const port = await freePort();
  const url = 'http://127.0.0.1:' + port;
  const env: NodeJS.ProcessEnv = { ...process.env, WAILS_WEBVIEW_DEBUG_PORT: String(port) };
  delete env.WAILS_DATA_DIR;
  const child = spawn(exe, show ? ['--show'] : [], { env, windowsHide: true, stdio: 'ignore' });
  if (!child.pid) throw new Error('Desktop did not start');
  const pid = child.pid;
  const running = () => child.exitCode === null && child.signalCode === null;

  // Closing both native windows destroys WebView2. Reattach to its
  // replacement when the user opens the app from the tray.
  async function attach(): Promise<Page> {
    await expect.poll(async () => {
      if (!running()) throw new Error('Desktop exited before opening a window');
      return fetch(url + '/json/version').then(r => r.ok, () => false);
    }, { timeout: 30_000 }).toBe(true);
    const browser = await chromium.connectOverCDP(url);
    const context = browser.contexts()[0];
    const page = context.pages()[0] ?? await context.waitForEvent('page', { timeout: 15_000 });
    await expect(page.getByRole('link', { name: 'General' })).toBeVisible({ timeout: 20_000 });
    return page;
  }
  async function widget(visible = true) {
    await expect.poll(() => native(pid, 'Has widget'), { timeout: 15_000 }).toBe(String(visible));
  }
  // Closes the widget the moment it appears, before the main window has finished shrinking.
  async function closeWidgetOnSight() {
    const watcher = spawn('powershell.exe', script(pid, 'Close widget'), { windowsHide: true, timeout: 15_000, stdio: ['ignore', 'pipe', 'ignore'] });
    await once(watcher.stdout, 'data');
  }
  async function closed() {
    await expect.poll(() => powershell(`@(Get-CimInstance Win32_Process -Filter "ParentProcessId=${pid} AND Name='msedgewebview2.exe'").Count`),
      { timeout: 15_000 }).toBe('0');
    expect(running()).toBe(true);
  }
  async function exit(label: 'Exit' | 'Exit desktop app') {
    native(pid, label);
    await expect.poll(running, { timeout: 15_000 }).toBe(false);
    expect(child.exitCode).toBe(0);
  }
  return { child, pid, attach, widget, closeWidgetOnSight, closed, exit };
}

export function seedBackground(dir: string, id: string, listen: string, secrets: Record<string, string>) {
  const sealed = powershell(`
Add-Type -AssemblyName System.Security
[Convert]::ToBase64String([Security.Cryptography.ProtectedData]::Protect(
  [Text.Encoding]::UTF8.GetBytes(${quote(JSON.stringify(secrets))}),
  [Text.Encoding]::UTF8.GetBytes(${quote(id)}), 'LocalMachine'))`);
  writeFileSync(join(dir, 'settings.json'), JSON.stringify({
    source: 'Local', displayID: 'USB\\VID_1CBE&PID_0092\\E2E92', displayName: 'TURZX E2E', limitStyle: 'gauges',
    roles: { displayEnabled: true, collectorEnabled: true, collectLimits: true, nodeId: 'desktop-pc', nodeName: 'Desktop PC',
      hubEnabled: true, hubId: 'desktop-hub', hubListen: listen, upstreamEnabled: true },
    rolesSecrets: sealed,
  }));
}
