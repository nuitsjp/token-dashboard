// Starts a local verification Hub and the server build with WAILS_MOCK_REMOTE_CONFIG=1
// so Stage 3 UI review can reproduce the multi-node topology with fixed data.
import { spawn } from 'node:child_process';
import { createServer } from 'node:http';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { WebSocketServer } from '../frontend/node_modules/ws/wrapper.mjs';

const root = resolve(import.meta.dirname, '..');
const port = Number(process.env.MOCK_UI_PORT || 34128);
const runDir = mkdtempSync(join(tmpdir(), 'td-mock-remote-config-'));
const dataDir = join(runDir, 'data');

const now = new Date();
const iso = now.toISOString();
const offlineIso = new Date(now.getTime() - 2 * 60 * 60 * 1000).toISOString();
const today = `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, '0')}-${String(now.getDate()).padStart(2, '0')}`;

const limits = {
  providers: [{
    provider: 'claude',
    accountLabel: 'demo',
    planLabel: 'Max',
    windows: [{ kind: 'session', label: '5-hour', showMeter: true, remainingPercent: 72, usedPercent: 28 }],
  }],
};

let localNodeId = 'home-main';

const hubServer = createServer((req, res) => {
  if (req.url === '/healthz') {
    res.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify({ status: 'ok', hubId: 'home-ubuntu' }));
  } else {
    res.writeHead(404).end();
  }
});

const sockets = new WebSocketServer({ server: hubServer, path: '/api/v1/ws' });
sockets.on('connection', (socket, req) => {
  const read = !!req.headers.authorization;
  const send = !!req.headers['x-ingest-authorization'];
  socket.send(JSON.stringify({ type: 'session.ready', payload: { read, send } }));
  if (read) {
    socket.send(JSON.stringify({
      type: 'usage.snapshot',
      payload: {
        hubId: 'home-ubuntu',
        generatedAt: iso,
        host: { nodeId: 'home-ubuntu-node', nodeName: 'home-ubuntu', hubName: 'home-ubuntu', collectorEnabled: true },
        limits,
        nodes: [
          {
            schemaVersion: 1,
            nodeId: 'home-ubuntu-node',
            nodeName: 'home-ubuntu',
            updatedAt: iso,
            lastSeenAt: iso,
            days: { [today]: { tokens: { input: 0 } } },
          },
          {
            schemaVersion: 1,
            nodeId: 'home-mini',
            nodeName: 'Home-Mini',
            displaySource: 'parent',
            updatedAt: iso,
            lastSeenAt: iso,
            days: { [today]: { tokens: { input: 260_440_000 } } },
            limitsUpdatedAt: iso,
            limits,
          },
          {
            schemaVersion: 1,
            nodeId: 'zrfg067961',
            nodeName: 'ZRFG067961',
            displaySource: 'parent',
            updatedAt: iso,
            lastSeenAt: iso,
            days: { [today]: { tokens: { input: 273_940_000 } } },
          },
          {
            schemaVersion: 1,
            nodeId: 'work-relay-node',
            nodeName: 'work-relay',
            via: ['work-relay'],
            viaHosts: { 'work-relay': { nodeId: 'work-relay-node', nodeName: 'work-relay', hubName: 'work-relay', collectorEnabled: true } },
            updatedAt: iso,
            lastSeenAt: iso,
            days: { [today]: { tokens: { input: 12_500_000 } } },
          },
          {
            schemaVersion: 1,
            nodeId: 'work-laptop',
            nodeName: 'Work-Laptop',
            via: ['work-relay'],
            viaHosts: { 'work-relay': { nodeId: 'work-relay-node', nodeName: 'work-relay', hubName: 'work-relay', collectorEnabled: true } },
            displaySource: 'parent',
            updatedAt: offlineIso,
            lastSeenAt: offlineIso,
            days: { [today]: { tokens: { input: 4_200_000 } } },
          },
          {
            schemaVersion: 1,
            nodeId: localNodeId,
            nodeName: 'HOME-MAIN',
            displaySource: 'parent',
            updatedAt: iso,
            lastSeenAt: iso,
            days: { [today]: { tokens: { input: 132_210_000 } } },
          },
        ],
      },
    }));
  }
  socket.on('message', raw => {
    const msg = JSON.parse(raw.toString());
    if (msg.type === 'usage.push' && send) {
      socket.send(JSON.stringify({ type: 'usage.result', id: msg.id, payload: { code: 'accepted' } }));
    }
  });
});

await new Promise(done => hubServer.listen(0, '127.0.0.1', done));
const hubPort = hubServer.address().port;
const hubUrl = `http://127.0.0.1:${hubPort}`;

const bin = resolve(root, 'bin', 'token-dashboard-server' + (process.platform === 'win32' ? '.exe' : ''));
const app = spawn(bin, [], {
  cwd: root,
  stdio: 'inherit',
  env: {
    ...process.env,
    WAILS_DATA_DIR: dataDir,
    WAILS_SERVER_PORT: String(port),
    WAILS_MOCK_REMOTE_CONFIG: '1',
  },
});

const baseUrl = `http://127.0.0.1:${port}`;
async function waitReady() {
  for (let i = 0; i < 60; i++) {
    try {
      const res = await fetch(baseUrl + '/');
      if (res.ok) return;
    } catch {}
    await new Promise(r => setTimeout(r, 200));
  }
  throw new Error('Server did not start in time');
}

async function wailsCall(methodName, args) {
  const res = await fetch(baseUrl + '/wails/runtime', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'x-wails-client-id': 'mock-remote-config-seed' },
    body: JSON.stringify({
      object: 0,
      method: 0,
      args: { 'call-id': String(Math.random()), methodName, args },
    }),
  });
  if (!res.ok) {
    throw new Error(`Wails call ${methodName} failed: ${res.status} ${await res.text()}`);
  }
  return res.json();
}

async function seedSettings() {
  const saved = await wailsCall('token-monitor-turzx/internal/settings.Service.Get', []);
  if (saved?.roles?.nodeId) localNodeId = saved.roles.nodeId;
  await wailsCall('token-monitor-turzx/internal/settings.Service.Save', [{
    source: 'Hub',
    url: hubUrl,
    token: 'mock-read-token',
    displayID: saved.displayID ?? '',
    limitStyle: saved.limitStyle ?? 'gauges',
    cycle: saved.cycle ?? false,
    cycleSeconds: saved.cycleSeconds ?? 10,
    serviceCycleSeconds: saved.serviceCycleSeconds ?? 10,
    awayMinutes: saved.awayMinutes ?? 10,
    presentation: saved.presentation,
    roles: {
      nodeId: localNodeId,
      nodeName: 'HOME-MAIN',
      collectorEnabled: true,
      collectLimits: true,
      hubEnabled: false,
      hubId: saved.roles?.hubId ?? 'home-main-hub',
      hubName: '',
      hubListen: '0.0.0.0:17321',
      upstreamEnabled: true,
      useDisplayHub: false,
      upstreamUrl: hubUrl,
      upstreamToken: 'mock-send-token',
      displayEnabled: true,
      allowRemoteUpdate: false,
      upstreamUpdateToken: 'mock-admin-token',
    },
  }]);
}

function cleanup() {
  hubServer.close();
  sockets.close();
  rmSync(runDir, { recursive: true, force: true });
}
app.on('error', err => { console.error(err); cleanup(); process.exitCode = 1; });
app.on('exit', code => { cleanup(); process.exitCode = code || 0; });
for (const sig of ['SIGINT', 'SIGTERM']) process.on(sig, () => app.kill(sig));

await waitReady();
await seedSettings();
writeFileSync(join(runDir, 'ready'), baseUrl + '/#/connection');
console.log(`UI: ${baseUrl}/#/connection`);
console.log(`Hub fixture: ${hubUrl}; data: ${dataDir}`);
console.log('Stage 3 remote config mock active (WAILS_MOCK_REMOTE_CONFIG=1). Stop with Ctrl+C.');
