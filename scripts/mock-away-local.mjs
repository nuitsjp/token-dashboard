// Supplies fixed tokscale responses. The UI preview also simulates app updates.
import { spawn, spawnSync } from 'node:child_process';
import { copyFileSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
const root = resolve(import.meta.dirname, '..');
const ui = process.argv.includes('--ui');
const runDir = mkdtempSync(join(tmpdir(), 'turzx-away-local-'));
const dataDir = join(runDir, 'data');
mkdirSync(join(dataDir, 'logs'), { recursive: true });
const write = (name, value) => writeFileSync(join(dataDir, name), JSON.stringify(value));
writeFileSync(join(dataDir, 'fake-tokscale'), '');
write('settings.json', {
  source: 'Local', displayID: 'USB\\VID_1A86&PID_5722\\USB35INCHIPSV2', displayName: 'TURZX 3.5-inch', limitStyle: 'gauges-35-landscape',
  // The away check runs at 10x speed. The UI preview uses the app's normal intervals.
  ...(ui ? {
    roles: { nodeName: 'Demo PC' },
    notifications: { enabled: true, limitWarnPercent: 20, limitCriticalPercent: 5, notifyReset: false, nodeOfflineMinutes: 0 },
  } : { cycle: true, cycleSeconds: 50 }),
});
const now = new Date();
const date = `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, '0')}-${String(now.getDate()).padStart(2, '0')}`;
if (ui) {
  // Each digit in a day selects a session below. Empty days have no activity.
  const sessions = [
    { client: 'gemini', modelId: 'gemini-2.5-pro', cost: 0.83, tokens: { input: 42000, output: 17000, cacheRead: 91000 } },
    { client: 'claude', modelId: 'claude-sonnet-4-5', cost: 3.17, tokens: { input: 94000, output: 48000, cacheRead: 285000 } },
    { client: 'codex', modelId: 'gpt-5.2', cost: 4.51, tokens: { input: 160000, output: 76000, cacheRead: 510000 } },
    { client: 'claude', modelId: 'claude-opus-4-5', cost: 9.28, tokens: { input: 178000, output: 89000, cacheRead: 960000 } },
    { client: 'codex', modelId: 'gpt-5.2', cost: 8.75, tokens: { input: 235000, output: 112000, cacheRead: 1480000 } },
  ];
  const history = [
    '1', '12', '3', '02', '24', '0', '', '13', '2', '14', '23', '3', '1', '0', '24',
    '3', '01', '2', '12', '', '0', '13', '14', '2', '04', '3', '01', '', '12', '3',
    '02', '14', '3', '12', '1', '', '23', '3', '14', '1', '02', '0', '', '13', '24',
    '03', '1', '12', '0', '', '4', '2', '13', '1', '24', '02', '', '1', '12', '3',
    '24', '2', '13', '0', '1', '23', '3', '12', '4', '14', '', '02', '2', '13', '1',
    '24', '3', '0', '1', '12', '14', '23', '4', '13', '1', '02', '3', '24', '2', '014',
  ];
  const contributions = [];
  for (const [index, activity] of history.entries()) {
    if (!activity) continue;
    const day = new Date(date);
    day.setUTCDate(day.getUTCDate() + index + 1 - history.length);
    const clients = Array.from(activity, id => sessions[id]);
    const tokenBreakdown = { input: 0, output: 0, cacheRead: 0 };
    const totals = { cost: 0 };
    for (const { cost, tokens } of clients) {
      totals.cost += cost;
      for (const key of Object.keys(tokenBreakdown)) tokenBreakdown[key] += tokens[key];
    }
    contributions.push({ date: day.toISOString().slice(0, 10), clients, tokenBreakdown, totals });
  }
  write('graph.json', { summary: { clients: ['claude', 'codex', 'gemini'] }, contributions });
  write('--offline.json', { contributions: contributions.slice(-1) });
  write('usage.json', [
    { provider: 'Claude', plan: 'Pro', metrics: [{ label: '5-hour', remaining_percent: 68 }, { label: 'Weekly', remaining_percent: 42 }] },
    { provider: 'Codex', plan: 'Plus', metrics: [{ label: '5-hour', remaining_percent: 87 }, { label: 'Weekly', remaining_percent: 23 }] },
    { provider: 'Gemini', plan: 'Pro', metrics: [{ label: 'Daily', remaining_percent: 54 }] },
  ]);
} else {
  write('graph.json', { summary: { clients: ['claude', 'codex'] }, contributions: [{ date, totals: { cost: 3 }, tokenBreakdown: { input: 3000 }, clients: [
    { client: 'claude', tokens: { input: 1000 }, cost: 1 }, { client: 'codex', tokens: { input: 2000 }, cost: 2 },
  ] }] });
  write('usage.json', [
    { provider: 'Claude', plan: 'Pro', metrics: [{ label: 'Session', remaining_percent: 40 }] },
    { provider: 'Codex', plan: 'Plus', metrics: [{ label: 'Session', remaining_percent: 70 }] },
  ]);
}
write('clients.json', { clients: [{ client: 'claude', sessionsPath: join(dataDir, 'logs') }] });
write('cursor.json', { synced: false, rows: 0, error: 'Not authenticated' });
const result = spawnSync('go', ['test', '-c', '-o', join(runDir, 'tokscale.exe'), './internal/localusage'], { cwd: root, stdio: 'inherit', windowsHide: true });
if (result.error || result.status !== 0) { rmSync(runDir, { recursive: true, force: true }); throw result.error ?? new Error('Cannot build the external CLI fixture'); }
copyFileSync(join(root, 'bin/token-dashboard-server.exe'), join(runDir, 'server.exe'));
const home = join(runDir, 'home');
mkdirSync(home);
const env = Object.fromEntries(Object.entries(process.env).filter(([name]) => !/(_HOME|_DIR|_PATH)$|^(XDG_|CODEX|CLAUDE|TOKSCALE)/i.test(name)));
Object.assign(env, { HOME: home, USERPROFILE: home, APPDATA: join(home, 'roaming'), LOCALAPPDATA: join(home, 'local'), WAILS_DATA_DIR: dataDir, WAILS_SERVER_PORT: '34127', WAILS_TEST_INTERVALS: ui ? '' : 'short' });
env.WAILS_UI_MOCK = ui ? '1' : '';
const app = spawn(join(runDir, 'server.exe'), [], { cwd: root, env, stdio: 'inherit', windowsHide: true });
const cleanup = () => rmSync(runDir, { recursive: true, force: true });
app.on('error', error => { console.error(error); cleanup(); process.exitCode = 1; });
app.on('exit', code => { cleanup(); process.exitCode = code || 0; });
process.on('SIGINT', () => app.kill());
process.on('SIGTERM', () => app.kill());
console.log(`UI: http://127.0.0.1:34127/${ui ? '#/dashboard' : ''}; PID: ${app.pid}; data: ${dataDir}`);
console.log('No USB output. Stop with Ctrl+C.');
