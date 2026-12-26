import { spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { copyFileSync, existsSync, mkdirSync, readFileSync, statSync, writeFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { buildTokscale } from '../native/tokscale/build.mjs';
const root = resolve(dirname(fileURLToPath(import.meta.url)), '..');
process.chdir(root);
const windows = process.platform === 'win32';
const cli = resolve('.tools', windows ? 'wails3.exe' : 'wails3');
const app = JSON.parse(readFileSync('build/app.json', 'utf8'));
// The release CI takes the version from the tag, and the desktop E2E also points the
// update source at a local folder. The values are fixed into the binary at build time;
// nothing reads them at run time. An unset value keeps the one in build/app.json.
const overrides = [['buildVersion', process.env.BUILD_APP_VERSION], ['buildUpdateSource', process.env.BUILD_UPDATE_SOURCE], ['buildUpdatePublicKey', process.env.BUILD_UPDATE_PUBLIC_KEY]]
  .filter(([, value]) => value);
if (process.env.BUILD_APP_VERSION) app.version = process.env.BUILD_APP_VERSION;
const arch = process.env.GOARCH || (process.arch === 'arm64' ? 'arm64' : 'amd64');
const target = resolve('bin', app.executable);
const server = resolve('bin', 'token-dashboard-server' + (windows ? '.exe' : ''));
function bundleResvg() {
  if (!windows) return;
  const target = resolve('bin', 'resvg.dll');
  const built = resolve('native', 'resvg', 'target', 'release', 'resvg.dll');
  if (!existsSync(built)) {
    run('cargo', ['build', '--manifest-path', resolve('native', 'resvg', 'Cargo.toml'), '--release']);
  }
  if (!existsSync(built)) throw new Error('resvg.dll のビルドに失敗しました。Rust (cargo) がインストールされていることを確認してください。');
  if (existsSync(target)) {
    const srcStat = statSync(built);
    const dstStat = statSync(target);
    if (srcStat.size === dstStat.size && dstStat.mtimeMs >= srcStat.mtimeMs) return;
  }
  copyFileSync(built, target);
}
function run(cmd, args, extra = {}) {
  const result = spawnSync(cmd, args, { stdio: 'inherit', ...extra });
  if (result.error) throw result.error;
  if (result.status !== 0) process.exit(result.status || 1);
}
function safeNSIS(value) {
  if (typeof value !== 'string' || /[\r\n"$]/.test(value)) throw new Error('App metadata contains unsupported NSIS characters');
  return value;
}
function check() {
  if (!/^[a-zA-Z][a-zA-Z0-9_.-]+$/.test(app.id) || !/^[a-zA-Z0-9_.-]+\.exe$/.test(app.executable)) throw new Error('Invalid id/executable in build/app.json');
  if (!/^\d+\.\d+\.\d+$/.test(app.version) || app.version.split('.').some(x => Number(x) > 65535)) throw new Error('version must be major.minor.patch (0..65535)');
  if (!['amd64', 'arm64'].includes(arch)) throw new Error('Unsupported architecture');
}
try {
  check(); mkdirSync('bin', { recursive: true });
  const command = process.argv[2];
  if (command === 'tokscale') {
    if (!windows) throw new Error('The Windows tokscale build must be run on Windows.');
    buildTokscale(arch);
  } else if (command === 'test-tokscale') {
    if (windows) buildTokscale(arch, true);
  } else if (command === 'desktop' || command === 'desktop-dev') {
    if (!windows) throw new Error('Windows desktop build must be run on Windows.');
    buildTokscale(arch);
    bundleResvg();
    const production = command === 'desktop';
    const toolHash = createHash('sha256').update(readFileSync('bin/tokscale.exe')).digest('hex');
    overrides.push(['buildTokscaleSHA256', toolHash]);
    // Identity and version come from app.json; the manifest file is a template.
    const manifest = readFileSync('build/windows/app.manifest', 'utf8').replaceAll('__APP_ID__', app.id).replaceAll('__APP_VERSION__', app.version);
    writeFileSync('bin/app.manifest', manifest);
    run(cli, ['generate', 'syso', '-manifest', 'bin/app.manifest', '-icon', 'build/windows/app.ico', '-arch', arch, '-out', `rsrc_windows_${arch}.syso`]);
    const ldflags = ['-H windowsgui', ...overrides.map(([name, value]) => `-X 'main.${name}=${value}'`)].join(' ');
    run(process.execPath, ['scripts/build-webview.mjs', '-trimpath', ...(production ? ['-tags', 'production'] : []), '-ldflags', ldflags, '-o', target, '.'], { env: { ...process.env, GOOS: 'windows', GOARCH: arch, CGO_ENABLED: '0' } });
  } else if (command === 'agent') {
    const goos = process.env.GOOS || (windows ? 'windows' : process.platform);
    const ext = goos === 'windows' ? '.exe' : '';
    const agentTarget = resolve('bin', `token-dashboard-agent${ext}`);
    const ldflags = [
      ['buildVersion', app.version],
      ['buildUpdateSource', process.env.BUILD_UPDATE_SOURCE || app.updateSource],
      ['buildUpdatePublicKey', process.env.BUILD_UPDATE_PUBLIC_KEY || app.updatePublicKey],
    ].map(([name, value]) => `-X 'main.${name}=${value}'`).join(' ');
    run('go', ['build', '-trimpath', '-ldflags', ldflags, '-o', agentTarget, './cmd/token-dashboard-agent'], {
      env: { ...process.env, GOOS: goos, GOARCH: arch, CGO_ENABLED: '0' },
    });
  } else if (command === 'server') {
    if (windows) buildTokscale(arch);
    bundleResvg();
    run('go', ['build', '-trimpath', '-tags', 'server,production', '-o', server, '.'], { env: { ...process.env, CGO_ENABLED: '0' } });
  } else if (command === 'run' || command === 'run-server') {
    run(command === 'run' ? target : server, []);
  } else if (command === 'package') {
    if (!windows) throw new Error('NSIS packaging must be run on Windows.');
    const include = [
      ['APP_ID', app.id], ['APP_NAME', app.name], ['APP_EXE', app.executable],
      ['APP_VERSION', app.version], ['APP_ARCH', arch],
      ['INSTALLER_NAME', `${app.executable.slice(0, -4)}-${app.version}-${arch}-setup.exe`],
    ].map(([key, value]) => `!define ${key} "${safeNSIS(value)}"`).join('\n') + '\n';
    writeFileSync('build/windows/nsis/app.nsh', '\ufeff' + include);
    const nsisCandidates = [process.env.NSIS_EXE,
      process.env['ProgramFiles(x86)'] && resolve(process.env['ProgramFiles(x86)'], 'NSIS/makensis.exe'),
      process.env.ProgramFiles && resolve(process.env.ProgramFiles, 'NSIS/makensis.exe')];
    const nsis = nsisCandidates.find(p => p && existsSync(p)) || 'makensis';
    run(nsis, ['/V3', 'build/windows/nsis/project.nsi']);
  } else throw new Error(`Unknown internal build action: ${command}`);
} catch (error) { console.error(error instanceof Error ? error.message : error); process.exitCode = 1; }
