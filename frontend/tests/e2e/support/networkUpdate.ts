import { expect } from '@playwright/test';
import { execFileSync, spawn, type ChildProcess } from 'node:child_process';
import { createHash } from 'node:crypto';
import { copyFileSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:net';
import { join, resolve } from 'node:path';

const root = resolve(import.meta.dirname, '../../../..');
const windows = process.platform === 'win32';
const os = windows ? 'windows' : 'linux';
const arch = process.arch === 'arm64' ? 'arm64' : 'amd64';
const ext = windows ? '.exe' : '';
const binary = 'token-dashboard-agent' + ext;
const version = '2.0.0';
const admin = 'update-e2e-management';
const ingest = 'update-e2e-ingest';
const read = 'update-e2e-read';
const hash = (path: string) => createHash('sha256').update(readFileSync(path)).digest('hex');
function hashIfPresent(path: string): string | null {
  try {
    return hash(path);
  } catch (error) {
    const code = (error as NodeJS.ErrnoException).code;
    if (code === 'ENOENT' || code === 'EBUSY' || code === 'EPERM') return null;
    throw error;
  }
}

function freePort(): Promise<number> {
  return new Promise((accept, reject) => {
    const socket = createServer();
    socket.on('error', reject);
    socket.listen(0, '127.0.0.1', () => {
      const addr = socket.address();
      socket.close(() => addr && typeof addr !== 'string' ? accept(addr.port) : reject(new Error('no port')));
    });
  });
}

// Build two real Agents and a desktop server with a test-only signing key.
// Only the local fixture can sign or receive an update. No GitHub access is needed.
function signedBuilds(work: string) {
  const releases = join(work, 'releases');
  mkdirSync(releases);
  const key = join(work, 'test.key');
  const tool = join(work, 'release' + ext);
  const go = (...args: string[]) => execFileSync('go', args, { cwd: root, env: { ...process.env, CGO_ENABLED: '0' } });
  go('build', '-trimpath', '-o', tool, './cmd/release');
  const pub = execFileSync(tool, ['keygen', '-out', key], { encoding: 'utf8' }).trim().split(' ').pop();
  const build = (name: string, current: string, desktop = false) => {
    const output = join(work, name + ext);
    const flags = "-X 'main.buildVersion=" + current + "' -X 'main.buildUpdateSource=" + releases +
      "' -X 'main.buildUpdatePublicKey=" + pub + "'";
    go('build', '-trimpath', ...(desktop ? ['-tags', 'server,production'] : []), '-ldflags', flags,
      '-o', output, desktop ? '.' : './cmd/token-dashboard-agent');
    return output;
  };
  const current = build('old-agent', '1.9.9');
  const next = build('token-dashboard-agent', version);
  const zip = join(releases, 'token-dashboard-agent-' + version + '-' + os + '-' + arch + '.zip');
  execFileSync('python', ['-m', 'zipfile', '-c', zip, next]);
  const installer = join(releases, 'test-setup.exe');
  writeFileSync(installer, 'server-only local installer fixture');
  function sign(file: string, ...options: string[]) {
    execFileSync(tool, ['manifest', '-key', key, '-installer', file, '-app-id', 'io.github.nuitsjp.token-dashboard',
      '-version', version, '-out', releases, ...options]);
  }
  sign(zip, '-agent-os', os, '-arch', arch);
  sign(installer, '-arch', arch);
  if (windows) copyFileSync(join(root, 'bin/resvg.dll'), join(work, 'resvg.dll'));
  return { current, next, before: build('before', '1.9.9', true), after: build('after', version, true) };
}

interface Agent { child: ChildProcess; path: string; url: string; dir: string }

async function startAgent(work: string, exe: string, name: string, parent?: Agent): Promise<Agent> {
  const dir = join(work, name);
  mkdirSync(dir);
  const listen = '127.0.0.1:' + await freePort();
  const path = join(dir, binary);
  copyFileSync(exe, path);
  const config = {
    nodeName: name, hubId: name, dataDir: join(dir, 'data'), allowRemoteUpdate: true,
    hub: { enabled: true, listen, ingestToken: ingest, readToken: read, updateToken: admin },
    upstream: parent && { enabled: true, url: parent.url, ingestToken: ingest },
  };
  writeFileSync(join(dir, 'agent.json'), JSON.stringify(config), { mode: 0o600 });
  const child = spawn(path, ['--config', 'agent.json'], { cwd: dir, windowsHide: true, stdio: 'ignore', env: { ...process.env,
    TOKEN_DASHBOARD_INGEST_TOKEN: ingest, TOKEN_DASHBOARD_READ_TOKEN: read, TOKEN_DASHBOARD_UPDATE_TOKEN: admin,
    TOKEN_DASHBOARD_UPSTREAM_INGEST_TOKEN: ingest, TOKEN_DASHBOARD_UPSTREAM_UPDATE_TOKEN: '' } });
  const url = 'http://' + listen;
  try {
    await expect.poll(() => fetch(url + '/healthz').then(r => r.ok, () => false), { timeout: 15_000 }).toBe(true);
  } catch (error) {
    child.kill();
    throw error;
  }
  return { child, path, url, dir };
}

function stopAgent(agent: Agent) {
  // Linux exec retains the PID. Windows starts a successor process, so only
  // match the executable in this test's unique temporary directory.
  if (!windows) { agent.child.kill(); return; }
  execFileSync('powershell.exe', ['-NoProfile', '-NonInteractive', '-Command',
    'Get-Process token-dashboard-agent -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq $env:TEST_AGENT_EXE } | Stop-Process; exit 0'],
  { env: { ...process.env, TEST_AGENT_EXE: agent.path }, windowsHide: true });
}

export { version, admin, ingest, read, hash, hashIfPresent, freePort, signedBuilds, startAgent, stopAgent, type Agent };
