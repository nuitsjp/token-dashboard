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
      via?: string[];
      days: Record<string, { tokens: { input: number }; costUsd: number }>;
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
}

interface SSEClient {
  events: () => SSEMessage[];
  nextEvent: (index: number, timeoutMs?: number) => Promise<SSEMessage>;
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
  throw new Error(`Timed out waiting for ${baseUrl}/healthz`);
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
    events: () => events,
    async nextEvent(index: number, timeoutMs = 6000): Promise<SSEMessage> {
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
  };
}

test('配下ノードの利用状況を上位Hubへ階層中継する', async () => {
  test.setTimeout(60_000);
  const workDir = mkdtempSync(join(tmpdir(), 'nesthub-e2e-'));
  const upperData = join(workDir, 'upper-data');
  const lowerData = join(workDir, 'lower-data');
  const ext = process.platform === 'win32' ? '.exe' : '';
  const srcBin = resolve(process.cwd(), '..', 'bin', `token-dashboard-agent${ext}`);
  const isolatedBin = join(workDir, `token-dashboard-agent${ext}`);
  const upperCfg = join(workDir, 'upper.json');
  const lowerCfg = join(workDir, 'lower.json');

  const upperIngestToken = 'e2e-upper-ingest-111';
  const upperReadToken = 'e2e-upper-read-222';
  const lowerIngestToken = 'e2e-lower-ingest-333';
  const lowerReadToken = 'e2e-lower-read-444';

  const state: {
    upperUrl: string;
    lowerUrl: string;
    upperProc: AgentHandle | null;
    lowerProc: AgentHandle | null;
    upperSSE: SSEClient | null;
    lowerSSE: SSEClient | null;
  } = {
    upperUrl: '',
    lowerUrl: '',
    upperProc: null,
    lowerProc: null,
    upperSSE: null,
    lowerSSE: null,
  };

  try {
    await test.step('分岐条件', async () => {
      expect(existsSync(srcBin)).toBe(true);
      copyFileSync(srcBin, isolatedBin);
      const upperPort = await freePort();
      const lowerPort = await freePort();
      state.upperUrl = `http://127.0.0.1:${upperPort}`;
      state.lowerUrl = `http://127.0.0.1:${lowerPort}`;
      writeFileSync(upperCfg, JSON.stringify({
        hubId: 'home-ubuntu',
        dataDir: upperData,
        hub: { enabled: true, listen: `127.0.0.1:${upperPort}` },
        collector: { enabled: false },
      }, null, 2));
      writeFileSync(lowerCfg, JSON.stringify({
        hubId: 'work-hub',
        dataDir: lowerData,
        hub: { enabled: true, listen: `127.0.0.1:${lowerPort}` },
        upstream: { enabled: true, url: `${state.upperUrl}/` },
        collector: { enabled: false },
      }, null, 2));
    });

    await test.step('手順1', async () => {
      state.upperProc = spawnAgent(isolatedBin, upperCfg, {
        TOKEN_DASHBOARD_INGEST_TOKEN: upperIngestToken,
        TOKEN_DASHBOARD_READ_TOKEN: upperReadToken,
      });
      state.lowerProc = spawnAgent(isolatedBin, lowerCfg, {
        TOKEN_DASHBOARD_INGEST_TOKEN: lowerIngestToken,
        TOKEN_DASHBOARD_READ_TOKEN: lowerReadToken,
        TOKEN_DASHBOARD_UPSTREAM_INGEST_TOKEN: upperIngestToken,
      });
      expect(await waitHealthz(state.upperUrl)).toEqual({ status: 'ok', hubId: 'home-ubuntu' });
      expect(await waitHealthz(state.lowerUrl)).toEqual({ status: 'ok', hubId: 'work-hub' });
      state.upperSSE = openSSE(`${state.upperUrl}/api/v1/stream`, upperReadToken);
      const snap = await state.upperSSE.nextEvent(0);
      expect(snap.event).toBe('snapshot');
      expect(snap.data.nodes).toEqual([]);
    });

    await test.step('手順2', async () => {
      const res = await fetch(`${state.lowerUrl}/api/v1/ingest`, {
        method: 'POST',
        headers: { Authorization: `Bearer ${lowerIngestToken}`, 'Content-Type': 'application/json' },
        body: JSON.stringify({
          nodes: [
            {
              nodeId: 'work-win-b',
              nodeName: 'Work Windows B',
              timezone: 'Asia/Tokyo',
              updatedAt: '2026-12-11T10:00:00Z',
              days: {
                '2026-12-10': { tokens: { input: 1000, output: 200, cacheRead: 300, cacheWrite: 10, reasoning: 5 }, costUsd: 0.25 },
                '2026-12-11': { tokens: { input: 400, output: 100, cacheRead: 0, cacheWrite: 0, reasoning: 0 }, costUsd: 0.10 },
              },
              limitsUpdatedAt: '2026-12-11T10:00:00Z',
              limits: {
                providers: [{
                  provider: 'claude',
                  accountLabel: 'work@example.com',
                  planLabel: 'Max',
                  windows: [{ kind: 'session', label: '5-hour', showMeter: true, remainingPercent: 75 }],
                }],
              },
            },
            {
              nodeId: 'work-win-c',
              nodeName: 'Work Windows C',
              timezone: 'Asia/Tokyo',
              updatedAt: '2026-12-11T10:05:00Z',
              days: {
                '2026-12-11': { tokens: { input: 800, output: 150, cacheRead: 50, cacheWrite: 0, reasoning: 0 }, costUsd: 0.18 },
              },
            },
          ],
        }),
      });
      expect(res.status).toBe(202);
      await expect.poll(() => existsSync(join(upperData, 'hub', 'nodes', 'work-win-b.json'))).toBe(true);
      await expect.poll(() => existsSync(join(upperData, 'hub', 'nodes', 'work-win-c.json'))).toBe(true);
      const upperB = JSON.parse(readFileSync(join(upperData, 'hub', 'nodes', 'work-win-b.json'), 'utf8'));
      expect(upperB.via).toEqual(['work-hub']);
      expect(upperB.days['2026-12-10'].tokens.input).toBe(1000);
      expect(upperB.days['2026-12-11'].tokens.input).toBe(400);
      await expect.poll(() =>
        state.upperSSE!.events().some(e => e.event === 'update' && e.data.nodes.some(n => n.nodeId === 'work-win-b' && n.via?.[0] === 'work-hub')),
      ).toBe(true);
    });

    await test.step('手順3', async () => {
      await state.upperSSE!.close();
      state.upperSSE = null;
      await state.upperProc!.stop();
      state.upperProc = null;

      state.lowerSSE = openSSE(`${state.lowerUrl}/api/v1/stream`, lowerReadToken);
      await state.lowerSSE.nextEvent(0);

      const res = await fetch(`${state.lowerUrl}/api/v1/ingest`, {
        method: 'POST',
        headers: { Authorization: `Bearer ${lowerIngestToken}`, 'Content-Type': 'application/json' },
        body: JSON.stringify({
          nodes: [{
            nodeId: 'work-win-b',
            updatedAt: '2026-12-11T12:00:00Z',
            days: {
              '2026-12-11': { tokens: { input: 2222, output: 333, cacheRead: 0, cacheWrite: 0, reasoning: 0 }, costUsd: 0.77 },
            },
          }],
        }),
      });
      expect(res.status).toBe(202);
      const localUpd = await state.lowerSSE.nextEvent(1);
      expect(localUpd.data.nodes[0].days['2026-12-11'].tokens.input).toBe(2222);
    });

    await test.step('手順4', async () => {
      state.upperProc = spawnAgent(isolatedBin, upperCfg, {
        TOKEN_DASHBOARD_INGEST_TOKEN: upperIngestToken,
        TOKEN_DASHBOARD_READ_TOKEN: upperReadToken,
      });
      await waitHealthz(state.upperUrl);
      state.upperSSE = openSSE(`${state.upperUrl}/api/v1/stream`, upperReadToken);
      await state.upperSSE.nextEvent(0);

      await expect.poll(() => {
        const bFile = join(upperData, 'hub', 'nodes', 'work-win-b.json');
        if (!existsSync(bFile)) return 0;
        const saved = JSON.parse(readFileSync(bFile, 'utf8'));
        return saved.days['2026-12-11']?.tokens?.input ?? 0;
      }, { timeout: 10_000 }).toBe(2222);

      const upperB = JSON.parse(readFileSync(join(upperData, 'hub', 'nodes', 'work-win-b.json'), 'utf8'));
      expect(upperB.days['2026-12-10'].tokens.input).toBe(1000);
    });

    await test.step('手順5', async () => {
      const rCycle = await fetch(`${state.lowerUrl}/api/v1/ingest`, {
        method: 'POST',
        headers: { Authorization: `Bearer ${lowerIngestToken}`, 'Content-Type': 'application/json' },
        body: JSON.stringify({
          nodes: [{
            nodeId: 'loop-node',
            via: ['home-ubuntu'],
            updatedAt: '2026-12-11T13:00:00Z',
            days: { '2026-12-11': { tokens: { input: 999 }, costUsd: 0.99 } },
          }],
        }),
      });
      expect(rCycle.status).toBe(202);

      const rHealthy = await fetch(`${state.lowerUrl}/api/v1/ingest`, {
        method: 'POST',
        headers: { Authorization: `Bearer ${lowerIngestToken}`, 'Content-Type': 'application/json' },
        body: JSON.stringify({
          nodes: [{
            nodeId: 'work-win-c',
            updatedAt: '2026-12-11T13:05:00Z',
            days: { '2026-12-11': { tokens: { input: 3456, output: 100 }, costUsd: 0.88 } },
          }],
        }),
      });
      expect(rHealthy.status).toBe(202);

      await expect.poll(() => {
        const cFile = join(upperData, 'hub', 'nodes', 'work-win-c.json');
        if (!existsSync(cFile)) return 0;
        const saved = JSON.parse(readFileSync(cFile, 'utf8'));
        return saved.days['2026-12-11']?.tokens?.input ?? 0;
      }, { timeout: 10_000 }).toBe(3456);
      expect(existsSync(join(upperData, 'hub', 'nodes', 'loop-node.json'))).toBe(false);
    });

    await test.step('受け入れ条件', async () => {
      await state.upperSSE!.close();
      state.upperSSE = null;
      await state.lowerSSE!.close();
      state.lowerSSE = null;
      await state.upperProc!.stop();
      state.upperProc = null;
      await state.lowerProc!.stop();
      state.lowerProc = null;

      // Restart both with a fresh upper data directory to confirm initial full sync on lower restart.
      rmSync(upperData, { recursive: true, force: true });
      state.upperProc = spawnAgent(isolatedBin, upperCfg, {
        TOKEN_DASHBOARD_INGEST_TOKEN: upperIngestToken,
        TOKEN_DASHBOARD_READ_TOKEN: upperReadToken,
      });
      await waitHealthz(state.upperUrl);
      state.lowerProc = spawnAgent(isolatedBin, lowerCfg, {
        TOKEN_DASHBOARD_INGEST_TOKEN: lowerIngestToken,
        TOKEN_DASHBOARD_READ_TOKEN: lowerReadToken,
        TOKEN_DASHBOARD_UPSTREAM_INGEST_TOKEN: upperIngestToken,
      });
      await waitHealthz(state.lowerUrl);

      await expect.poll(() => {
        const bFile = join(upperData, 'hub', 'nodes', 'work-win-b.json');
        if (!existsSync(bFile)) return false;
        const saved = JSON.parse(readFileSync(bFile, 'utf8'));
        return saved.days['2026-12-10']?.tokens?.input === 1000 && saved.days['2026-12-11']?.tokens?.input === 2222;
      }, { timeout: 10_000 }).toBe(true);
      expect(existsSync(join(upperData, 'hub', 'nodes', 'loop-node.json'))).toBe(false);

      const logs = state.upperProc.stderr() + state.lowerProc.stderr();
      for (const secret of [upperIngestToken, upperReadToken, lowerIngestToken, lowerReadToken]) {
        expect(logs).not.toContain(secret);
      }
    });
  } finally {
    if (state.upperSSE) await state.upperSSE.close();
    if (state.lowerSSE) await state.lowerSSE.close();
    if (state.upperProc) await state.upperProc.stop();
    if (state.lowerProc) await state.lowerProc.stop();
    rmSync(workDir, { recursive: true, force: true });
  }
});
