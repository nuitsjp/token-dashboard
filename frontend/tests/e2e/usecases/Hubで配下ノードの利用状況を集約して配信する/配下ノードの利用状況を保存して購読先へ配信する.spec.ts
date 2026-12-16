import { expect, test } from '@playwright/test';
import { spawn, type ChildProcess } from 'node:child_process';
import { copyFileSync, existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';

import { subscribe, type Subscription, push, rejectedStatus } from '../../support/hub-link';

interface AgentHandle {
  child: ChildProcess;
  stderr: () => string;
  stop: () => Promise<void>;
  waitExit: () => Promise<number | null>;
}

function freePort(): Promise<number> {
  return new Promise((resolvePort, reject) => {
    const srv = createServer();
    srv.listen(0, '127.0.0.1', () => {
      const addr = srv.address();
      if (!addr || typeof addr === 'string') {
        srv.close(() => reject(new Error('failed to allocate port')));
        return;
      }
      srv.close(() => resolvePort(addr.port));
    });
    srv.on('error', reject);
  });
}

async function waitHealthz(baseUrl: string, timeoutMs = 5000): Promise<{ status: string; hubId: string }> {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      const res = await fetch(`${baseUrl}/healthz`);
      if (res.ok) return (await res.json()) as { status: string; hubId: string };
    } catch {
      // retry until listening
    }
    await new Promise(r => setTimeout(r, 100));
  }
  throw new Error('Timed out waiting for /healthz');
}

function spawnAgent(exePath: string, configPath: string, envExtra: Record<string, string>): AgentHandle {
  let stderr = '';
  const child = spawn(exePath, ['--config', configPath], {
    env: { ...process.env, ...envExtra },
    stdio: ['ignore', 'pipe', 'pipe'],
  });
  child.stderr?.on('data', chunk => {
    stderr += chunk.toString('utf8');
  });
  return {
    child,
    stderr: () => stderr,
    async stop() {
      if (child.exitCode !== null) return;
      child.kill();
      await new Promise<void>(resolveStop => {
        child.once('exit', () => resolveStop());
      });
    },
    waitExit() {
      return new Promise<number | null>(resolveExit => {
        child.once('exit', code => resolveExit(code));
      });
    },
  };
}

test('配下ノードの利用状況を保存して購読先へ配信する', async () => {
  test.setTimeout(60_000);
  const workDir = mkdtempSync(join(tmpdir(), 'hub-e2e-'));
  const dataDir = join(workDir, 'data');
  const ext = process.platform === 'win32' ? '.exe' : '';
  const srcBin = resolve(process.cwd(), '..', 'bin', `token-dashboard-agent${ext}`);
  const isolatedBin = join(workDir, `token-dashboard-agent${ext}`);
  const cfgPath = join(workDir, 'agent.json');
  const ingestToken = 'e2e-ingest-secret-token-001';
  const readToken = 'e2e-read-secret-token-002';

  let port = 0;
  let baseUrl = '';
  const state: { proc: AgentHandle | null; stream: Subscription | null } = { proc: null, stream: null };

  try {
    await test.step('開始条件', async () => {
      expect(existsSync(srcBin)).toBe(true);
      copyFileSync(srcBin, isolatedBin);
      expect(existsSync(join(workDir, `tokscale${ext}`))).toBe(false);
      port = await freePort();
      baseUrl = `http://127.0.0.1:${port}`;
      writeFileSync(cfgPath, JSON.stringify({
        hubId: 'home-ubuntu',
        dataDir,
        hub: { enabled: true, listen: `127.0.0.1:${port}` },
        collector: { enabled: false },
      }, null, 2));
    });

    await test.step('手順1', async () => {
      state.proc = spawnAgent(isolatedBin, cfgPath, {
        TOKEN_DASHBOARD_INGEST_TOKEN: ingestToken,
        TOKEN_DASHBOARD_READ_TOKEN: readToken,
      });
      const health = await waitHealthz(baseUrl);
      expect(health).toEqual({ status: 'ok', hubId: 'home-ubuntu' });
    });

    await test.step('手順2', async () => {
      state.stream = subscribe(baseUrl, readToken, ingestToken);
      const snapshot = await state.stream.nextEvent(0);
      expect(snapshot.type).toBe('usage.snapshot');
      expect(snapshot.payload.hubId).toBe('home-ubuntu');
      expect(snapshot.payload.nodes).toEqual([]);
      expect(snapshot.payload.limits.providers).toEqual([]);
    });

    await test.step('手順3', async () => {
      const res = await push(baseUrl, ingestToken, {
          nodes: [
            {
              nodeId: 'home-win-a',
              nodeName: 'Home Windows A',
              timezone: 'Asia/Tokyo',
              updatedAt: '2026-12-11T10:00:00Z',
              days: {
                '2026-12-10': {
                  tokens: { input: 1000, output: 200, cacheRead: 500, cacheWrite: 50, reasoning: 10 },
                  costUsd: 0.42,
                  clients: { 'claude-code': { tokens: { input: 1000, output: 200, cacheRead: 500, cacheWrite: 50, reasoning: 10 }, costUsd: 0.42 } },
                  models: { 'claude-sonnet-4-5': { tokens: { input: 1000, output: 200, cacheRead: 500, cacheWrite: 50, reasoning: 10 }, costUsd: 0.42 } },
                },
                '2026-12-11': {
                  tokens: { input: 300, output: 100, cacheRead: 0, cacheWrite: 0, reasoning: 0 },
                  costUsd: 0.15,
                },
              },
              limitsUpdatedAt: '2026-12-11T10:00:00Z',
              limits: {
                providers: [{
                  provider: 'claude',
                  accountLabel: 'user@example.com',
                  planLabel: 'Max',
                  windows: [{ kind: 'session', label: '5-hour', showMeter: true, remainingPercent: 80, usedPercent: 20 }],
                }],
              },
            },
            {
              nodeId: 'work-win-a',
              nodeName: 'Work Windows A',
              timezone: 'Asia/Tokyo',
              via: ['work-hub'],
              updatedAt: '2026-12-11T11:00:00Z',
              days: {
                '2026-12-11': {
                  tokens: { input: 5000, output: 800, cacheRead: 2000, cacheWrite: 100, reasoning: 50 },
                  costUsd: 1.25,
                },
              },
              limitsUpdatedAt: '2026-12-11T11:00:00Z',
              limits: {
                providers: [{
                  provider: 'claude',
                  accountLabel: 'user@example.com',
                  planLabel: 'Max',
                  windows: [{ kind: 'session', label: '5-hour', showMeter: true, remainingPercent: 62, usedPercent: 38 }],
                }],
              },
            },
          ],
        });
      expect(res).toBe('accepted');
      const upd = await state.stream!.nextEvent(1);
      expect(upd.type).toBe('usage.update');
      expect(upd.payload.nodes).toHaveLength(2);
      expect(upd.payload.limits.providers).toHaveLength(1);
      expect(upd.payload.limits.providers[0].windows[0].remainingPercent).toBe(62);
      expect(existsSync(join(dataDir, 'hub', 'nodes', 'home-win-a.json'))).toBe(true);
      expect(existsSync(join(dataDir, 'hub', 'nodes', 'work-win-a.json'))).toBe(true);
    });

    await test.step('手順4', async () => {
      const res = await state.stream!.push('same-link', {
          nodes: [{
            nodeId: 'home-win-a',
            updatedAt: '2026-12-11T12:00:00Z',
            days: {
              '2026-12-11': {
                tokens: { input: 900, output: 250, cacheRead: 100, cacheWrite: 0, reasoning: 20 },
                costUsd: 0.35,
              },
            },
          }],
        });
      expect(res).toBe('accepted');
      const upd = await state.stream!.nextEvent(2);
      expect(upd.type).toBe('usage.update');
      expect(Object.keys(upd.payload.nodes[0].days)).toEqual(['2026-12-11']);
      const savedA = JSON.parse(readFileSync(join(dataDir, 'hub', 'nodes', 'home-win-a.json'), 'utf8'));
      expect(savedA.days['2026-12-10'].tokens.input).toBe(1000);
      expect(savedA.days['2026-12-11'].tokens.input).toBe(900);
      expect(savedA.limits.providers).toHaveLength(1);
    });

    await test.step('手順5', async () => {
      await state.stream!.close();
      state.stream = null;
      await state.proc!.stop();
      state.proc = spawnAgent(isolatedBin, cfgPath, {
        TOKEN_DASHBOARD_INGEST_TOKEN: ingestToken,
        TOKEN_DASHBOARD_READ_TOKEN: readToken,
      });
      await waitHealthz(baseUrl);
      state.stream = subscribe(baseUrl, readToken);
      const restored = await state.stream.nextEvent(0);
      expect(restored.type).toBe('usage.snapshot');
      expect(restored.payload.nodes).toHaveLength(2);
      const nodeA = restored.payload.nodes.find(n => n.nodeId === 'home-win-a');
      const nodeB = restored.payload.nodes.find(n => n.nodeId === 'work-win-a');
      expect(nodeA?.days['2026-12-10'].tokens.input).toBe(1000);
      expect(nodeA?.days['2026-12-10'].clients?.['claude-code']?.tokens.input).toBe(1000);
      expect(nodeA?.days['2026-12-10'].models?.['claude-sonnet-4-5']?.tokens.input).toBe(1000);
      expect(nodeA?.days['2026-12-11'].tokens.input).toBe(900);
      expect(nodeB?.days['2026-12-11'].tokens.input).toBe(5000);
      expect(nodeB?.via).toEqual(['work-hub']);
      expect(restored.payload.limits.providers).toHaveLength(1);
      expect(restored.payload.limits.providers[0].windows[0].remainingPercent).toBe(62);
    });

    await test.step('受け入れ条件', async () => {
      expect(await rejectedStatus(baseUrl, 'X-Ingest-Authorization')).toBe(401);
      expect(await rejectedStatus(baseUrl, 'Authorization')).toBe(401);

      expect(await state.stream!.push('read-only', {
        nodes: [{ nodeId: 'forbidden', updatedAt: '2026-12-11T13:00:00Z', days: {} }],
      })).toBe('unauthorized');
      expect(existsSync(join(dataDir, 'hub', 'nodes', 'forbidden.json'))).toBe(false);

      const cycle = await push(baseUrl, ingestToken, {
          nodes: [{
            nodeId: 'cycle-node',
            via: ['work-hub', 'home-ubuntu'],
            updatedAt: '2026-12-11T13:00:00Z',
            days: {},
          }],
        });
      expect(cycle).toBe('cycle');
      expect(existsSync(join(dataDir, 'hub', 'nodes', 'cycle-node.json'))).toBe(false);
      expect(state.stream!.events().length).toBe(1);

      const stderr = state.proc!.stderr();
      expect(stderr).not.toContain(ingestToken);
      expect(stderr).not.toContain(readToken);
    });
  } finally {
    if (state.stream) await state.stream.close();
    if (state.proc) await state.proc.stop();
    rmSync(workDir, { recursive: true, force: true });
  }
});
