import { expect, test } from '@playwright/test';
import { spawn, type ChildProcess } from 'node:child_process';
import { copyFileSync, existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';

interface SSEMessage {
  event: string;
  data: {
    hubId: string;
    nodes: Array<{
      nodeId: string;
      nodeName?: string;
      via?: string[];
      days: Record<string, {
        tokens: { input: number; output: number; cacheRead: number; cacheWrite: number; reasoning: number };
        costUsd: number;
        clients?: Record<string, { tokens: { input: number }; costUsd: number }>;
        models?: Record<string, { tokens: { input: number }; costUsd: number }>;
      }>;
      limits?: { providers: Array<{ provider: string; accountLabel: string; windows: Array<{ remainingPercent?: number }> }> };
    }>;
    limits: {
      providers: Array<{
        provider: string;
        accountLabel: string;
        windows: Array<{ remainingPercent?: number }>;
      }>;
    };
  };
}

interface AgentHandle {
  child: ChildProcess;
  stderr: () => string;
  stop: () => Promise<void>;
  waitExit: () => Promise<number | null>;
}

interface SSEClient {
  nextEvent: (index: number, timeoutMs?: number) => Promise<SSEMessage>;
  count: () => number;
  close: () => Promise<void>;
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

function openSSE(url: string, token: string): SSEClient {
  const ctrl = new AbortController();
  const events: SSEMessage[] = [];
  const waiters: Array<() => void> = [];
  let buffer = '';

  const done = (async () => {
    const res = await fetch(url, {
      headers: { Authorization: `Bearer ${token}`, Accept: 'text/event-stream' },
      signal: ctrl.signal,
    });
    expect(res.status).toBe(200);
    const reader = res.body!.getReader();
    const decoder = new TextDecoder();
    while (true) {
      const { value, done: streamDone } = await reader.read();
      if (streamDone) break;
      buffer += decoder.decode(value, { stream: true });
      let idx: number;
      while ((idx = buffer.indexOf('\n\n')) !== -1) {
        const block = buffer.slice(0, idx);
        buffer = buffer.slice(idx + 2);
        let event = '';
        const dataLines: string[] = [];
        for (const line of block.split('\n')) {
          if (line.startsWith('event:')) event = line.slice(6).trim();
          else if (line.startsWith('data:')) dataLines.push(line.slice(5).trim());
        }
        if (event) {
          events.push({ event, data: JSON.parse(dataLines.join('\n')) as SSEMessage['data'] });
          while (waiters.length > 0) waiters.shift()!();
        }
      }
    }
  })().catch(() => undefined);

  return {
    async nextEvent(index: number, timeoutMs = 5000): Promise<SSEMessage> {
      const deadline = Date.now() + timeoutMs;
      while (events.length <= index) {
        if (Date.now() > deadline) throw new Error(`Timed out waiting for SSE event #${index}`);
        await new Promise<void>(resolveWait => {
          const timer = setTimeout(resolveWait, 100);
          waiters.push(() => {
            clearTimeout(timer);
            resolveWait();
          });
        });
      }
      return events[index];
    },
    count: () => events.length,
    close: async () => {
      ctrl.abort();
      await done;
    },
  };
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
  const state: { proc: AgentHandle | null; sse: SSEClient | null } = { proc: null, sse: null };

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
      state.sse = openSSE(`${baseUrl}/api/v1/stream`, readToken);
      const snapshot = await state.sse.nextEvent(0);
      expect(snapshot.event).toBe('snapshot');
      expect(snapshot.data.hubId).toBe('home-ubuntu');
      expect(snapshot.data.nodes).toEqual([]);
      expect(snapshot.data.limits.providers).toEqual([]);
    });

    await test.step('手順3', async () => {
      const res = await fetch(`${baseUrl}/api/v1/ingest`, {
        method: 'POST',
        headers: { Authorization: `Bearer ${ingestToken}`, 'Content-Type': 'application/json' },
        body: JSON.stringify({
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
        }),
      });
      expect(res.status).toBe(202);
      const upd = await state.sse!.nextEvent(1);
      expect(upd.event).toBe('update');
      expect(upd.data.nodes).toHaveLength(2);
      expect(upd.data.limits.providers).toHaveLength(1);
      expect(upd.data.limits.providers[0].windows[0].remainingPercent).toBe(62);
      expect(existsSync(join(dataDir, 'hub', 'nodes', 'home-win-a.json'))).toBe(true);
      expect(existsSync(join(dataDir, 'hub', 'nodes', 'work-win-a.json'))).toBe(true);
    });

    await test.step('手順4', async () => {
      const res = await fetch(`${baseUrl}/api/v1/ingest`, {
        method: 'POST',
        headers: { Authorization: `Bearer ${ingestToken}`, 'Content-Type': 'application/json' },
        body: JSON.stringify({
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
        }),
      });
      expect(res.status).toBe(202);
      const upd = await state.sse!.nextEvent(2);
      expect(upd.event).toBe('update');
      expect(Object.keys(upd.data.nodes[0].days)).toEqual(['2026-12-11']);
      const savedA = JSON.parse(readFileSync(join(dataDir, 'hub', 'nodes', 'home-win-a.json'), 'utf8'));
      expect(savedA.days['2026-12-10'].tokens.input).toBe(1000);
      expect(savedA.days['2026-12-11'].tokens.input).toBe(900);
      expect(savedA.limits.providers).toHaveLength(1);
    });

    await test.step('手順5', async () => {
      await state.sse!.close();
      state.sse = null;
      await state.proc!.stop();
      state.proc = spawnAgent(isolatedBin, cfgPath, {
        TOKEN_DASHBOARD_INGEST_TOKEN: ingestToken,
        TOKEN_DASHBOARD_READ_TOKEN: readToken,
      });
      await waitHealthz(baseUrl);
      state.sse = openSSE(`${baseUrl}/api/v1/stream`, readToken);
      const restored = await state.sse.nextEvent(0);
      expect(restored.event).toBe('snapshot');
      expect(restored.data.nodes).toHaveLength(2);
      const nodeA = restored.data.nodes.find(n => n.nodeId === 'home-win-a');
      const nodeB = restored.data.nodes.find(n => n.nodeId === 'work-win-a');
      expect(nodeA?.days['2026-12-10'].tokens.input).toBe(1000);
      expect(nodeA?.days['2026-12-10'].clients?.['claude-code']?.tokens.input).toBe(1000);
      expect(nodeA?.days['2026-12-10'].models?.['claude-sonnet-4-5']?.tokens.input).toBe(1000);
      expect(nodeA?.days['2026-12-11'].tokens.input).toBe(900);
      expect(nodeB?.days['2026-12-11'].tokens.input).toBe(5000);
      expect(nodeB?.via).toEqual(['work-hub']);
      expect(restored.data.limits.providers).toHaveLength(1);
      expect(restored.data.limits.providers[0].windows[0].remainingPercent).toBe(62);
    });

    await test.step('受け入れ条件', async () => {
      const badIngest = await fetch(`${baseUrl}/api/v1/ingest`, {
        method: 'POST',
        headers: { Authorization: 'Bearer wrong-token', 'Content-Type': 'application/json' },
        body: JSON.stringify({ nodes: [] }),
      });
      expect(badIngest.status).toBe(401);

      const badStream = await fetch(`${baseUrl}/api/v1/stream`, {
        headers: { Authorization: 'Bearer wrong-token' },
      });
      expect(badStream.status).toBe(401);

      const cycle = await fetch(`${baseUrl}/api/v1/ingest`, {
        method: 'POST',
        headers: { Authorization: `Bearer ${ingestToken}`, 'Content-Type': 'application/json' },
        body: JSON.stringify({
          nodes: [{
            nodeId: 'cycle-node',
            via: ['work-hub', 'home-ubuntu'],
            updatedAt: '2026-12-11T13:00:00Z',
            days: {},
          }],
        }),
      });
      expect(cycle.status).toBe(409);
      expect(existsSync(join(dataDir, 'hub', 'nodes', 'cycle-node.json'))).toBe(false);
      expect(state.sse!.count()).toBe(1);

      const stderr = state.proc!.stderr();
      expect(stderr).not.toContain(ingestToken);
      expect(stderr).not.toContain(readToken);
    });
  } finally {
    if (state.sse) await state.sse.close();
    if (state.proc) await state.proc.stop();
    rmSync(workDir, { recursive: true, force: true });
  }
});
