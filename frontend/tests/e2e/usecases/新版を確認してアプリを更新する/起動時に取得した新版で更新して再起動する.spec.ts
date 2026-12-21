import { test, expect } from '@playwright/test';
import { spawnSync } from 'node:child_process';
import { createHash, generateKeyPairSync, sign } from 'node:crypto';
import { copyFileSync, existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { appProcesses, launch, powershell, pressButton, waitFor, windowState } from '../../support/desktop';

// Installs the real desktop build, so it runs only through `node scripts/run.mjs test:desktop`.
// The task tray cannot be driven by UI Automation: starting the app again stands in for
// clicking the tray icon (the running instance shows its window), and the tray menu item
// is not checked here. The update source is a local folder fixed into both builds.
const root = resolve(import.meta.dirname, '../../../../..');
const appID = 'io.github.nuitsjp.token-dashboard';
const installDir = join(process.env.LOCALAPPDATA ?? '', 'Programs', appID);
const installedExe = join(installDir, 'token-dashboard.exe');
const installer = (version: string) => `token-dashboard-${version}-amd64-setup.exe`;
const hubURL = 'http://127.0.0.1:9';
const registry = (key: string, value: string) => powershell(`(Get-ItemProperty -Path 'HKCU:\\${key}' -ErrorAction SilentlyContinue).'${value}'`);
const shortcutID = () => powershell(`(New-Object -ComObject Shell.Application).Namespace([Environment]::GetFolderPath('Programs')).ParseName('Token Dashboard.lnk').ExtendedProperty('System.AppUserModel.ID')`);
const runKey = () => registry('Software\\Microsoft\\Windows\\CurrentVersion\\Run', appID);
const installedVersion = () => registry(`Software\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\${appID}`, 'DisplayVersion');

function build(version: string, source: string, publicKey: string) {
  const result = spawnSync('node', ['scripts/run.mjs', 'package'], { cwd: root, stdio: 'inherit',
    env: { ...process.env, BUILD_APP_VERSION: version, BUILD_UPDATE_SOURCE: source, BUILD_UPDATE_PUBLIC_KEY: publicKey } });
  if (result.status !== 0) throw new Error(`package ${version} failed`);
  return join(root, 'bin', installer(version));
}

// The same envelope as cmd/release: the signature covers the exact payload bytes.
function publishRelease(source: string, file: string, version: string, key: ReturnType<typeof generateKeyPairSync>['privateKey']) {
  const data = readFileSync(file);
  const payload = Buffer.from(JSON.stringify({ appID, version, os: 'windows', arch: 'amd64', filename: installer(version),
    size: data.length, sha256: createHash('sha256').update(data).digest('hex'), notes: '' }));
  copyFileSync(file, join(source, installer(version)));
  writeFileSync(join(source, 'update.json'), JSON.stringify({ payload: payload.toString('base64'), signature: sign(null, payload, key).toString('base64') }));
  return createHash('sha256').update(data).digest('hex');
}

// A saved connection in the same form as internal/settings (DPAPI, current user, app ID as entropy).
function saveSettings(dataDir: string) {
  const plain = JSON.stringify({ url: hubURL, token: 'e2e-hub-token' });
  const sealed = powershell(`Add-Type -AssemblyName System.Security
[Convert]::ToBase64String([Security.Cryptography.ProtectedData]::Protect([Text.Encoding]::UTF8.GetBytes('${plain}'), [Text.Encoding]::UTF8.GetBytes('${appID}'), 'CurrentUser'))`);
  mkdirSync(dataDir, { recursive: true });
  writeFileSync(join(dataDir, 'settings.json'), JSON.stringify({ source: 'Hub', connection: sealed, displayID: '', displayName: '' }, null, 2));
}

function uninstall() {
  for (const pid of appProcesses(installedExe)) process.kill(pid);
  if (!existsSync(join(installDir, 'uninstall.exe'))) return;
  // A copy runs the uninstaller in place, so the call returns after the files are removed.
  const copy = join(tmpdir(), 'token-monitor-turzx-e2e-uninstall.exe');
  copyFileSync(join(installDir, 'uninstall.exe'), copy);
  spawnSync(copy, ['/S', `_?=${installDir}`]);
  rmSync(copy, { force: true });
  rmSync(installDir, { recursive: true, force: true });
}

test('起動時に取得した新版で、確認後に更新して再起動する @desktop', async () => {
  test.skip(process.env.DESKTOP_E2E !== '1', 'installs the desktop app; run node scripts/run.mjs test:desktop');
  test.setTimeout(15 * 60_000);
  expect(powershell('@(Get-Process token-dashboard -ErrorAction SilentlyContinue).Count'), 'stop every running Token Dashboard first').toBe('0');
  expect(existsSync(installedExe), 'uninstall Token Dashboard first').toBe(false);
  const work = mkdtempSync(join(tmpdir(), 'turzx-update-e2e-'));
  const source = join(work, 'release');
  const dataDir = join(work, 'data');
  const env = { ...process.env, WAILS_DATA_DIR: dataDir };
  mkdirSync(source);
  let oldPid = 0;
  try {
    await test.step('開始条件', async () => {
      const { publicKey, privateKey } = generateKeyPairSync('ed25519');
      const rawKey = publicKey.export({ format: 'der', type: 'spki' }).subarray(-32).toString('base64');
      const current = join(work, installer('0.1.0'));
      copyFileSync(build('0.1.0', source, rawKey), current);
      publishRelease(source, build('0.2.0', source, rawKey), '0.2.0', privateKey);
      saveSettings(dataDir);
      expect(spawnSync(current, ['/S']).status).toBe(0);
      expect(installedVersion()).toBe('0.1.0');
      expect(shortcutID()).toBe(appID);
      expect(runKey()).toBe(`"${installedExe}"`);
      launch(installedExe, env);
      oldPid = (await waitFor('the app to start', () => appProcesses(installedExe)))[0];
      launch(installedExe, env); // shows the window before the check finishes
    });
    await test.step('手順1', async () => {
      const expected = createHash('sha256').update(readFileSync(join(source, installer('0.2.0')))).digest('hex');
      const staged = await waitFor('the staged installer', () => {
        const updates = join(dataDir, 'updates');
        const dirs = existsSync(updates) ? readdirSync(updates) : [];
        const file = dirs.map(dir => join(updates, dir, installer('0.2.0'))).find(existsSync);
        return file && createHash('sha256').update(readFileSync(file)).digest('hex') === expected && file;
      });
      expect(staged).toContain(join(dataDir, 'updates'));
    });
    await test.step('手順2', async () => {
      await waitFor('the automatic update notification', () => windowState(oldPid).names.includes('Update to v0.2.0'));
      pressButton(oldPid, 'Check for updates');
      await waitFor('the manual check result', () => windowState(oldPid).names.includes('Update to v0.2.0'));
    });
    await test.step('手順3', async () => {
      launch(installedExe, env);
      const window = windowState(oldPid);
      expect(window.title).toBe('Token Dashboard v0.1.0');
      expect(window.text).toContain('Version 0.1.0');
      expect(window.names).toContain('Check for updates');
      expect(window.names).toContain('Update to v0.2.0');
      expect(window.names.indexOf('Update to v0.2.0')).toBeGreaterThan(window.names.indexOf('Check for updates'));
    });
    await test.step('手順4', async () => {
      pressButton(oldPid, 'Update to v0.2.0');
      await waitFor('the old version to exit', () => !appProcesses(installedExe).includes(oldPid));
    });
    await test.step('手順5', async () => {
      await waitFor('the new version to start', () => appProcesses(installedExe).length > 0);
      expect(installedVersion()).toBe('0.2.0');
      expect(shortcutID()).toBe(appID);
      expect(runKey()).toBe(`"${installedExe}"`);

      // A second launch would open the window and mask a silent restart.
      const window = windowState(appProcesses(installedExe)[0]);
      expect(window.title).toBe('Token Dashboard v0.2.0');
      expect(window.names.filter(name => name === 'Dashboard').length).toBeGreaterThanOrEqual(2);
      expect(window.text).toContain('Version 0.2.0');
      expect(window.names).not.toContain('Update to v0.2.0');
      const pid = appProcesses(installedExe)[0];
      await waitFor('the automatic check after restart', () => windowState(pid).text.includes('Up to date'));
      pressButton(pid, 'Check for updates');
      await waitFor('the latest version result', () => windowState(pid).text.includes('Up to date'));
    });
    await test.step('受け入れ条件', async () => {
      // The update kept the saved connection, and the same version is not staged again.
      expect(windowState(appProcesses(installedExe)[0], true).hubURL).toBe(hubURL);
      const updates = join(dataDir, 'updates');
      expect(existsSync(updates) ? readdirSync(updates) : []).toEqual([]);
    });
  } finally {
    uninstall();
    // WebView2 may still be releasing its profile after the app exits.
    rmSync(work, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
  }
  expect(existsSync(installedExe)).toBe(false);
  expect(runKey()).toBe('');
});
