import { expect, test } from '@playwright/test';
import { spawn, type ChildProcess } from 'node:child_process';
import { appendFileSync, copyFileSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { localHome } from '../../support/local';

import { subscribe, type Subscription } from '../../support/hub-link';

interface AgentHandle {
  child: ChildProcess;
  stderr: () => string;
  stop: () => Promise<void>;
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
      // retry
    }
    await new Promise(r => setTimeout(r, 100));
  }
  throw new Error(`Timed out waiting for ${baseUrl}/healthz`);
}

function spawnAgent(exePath: string, configPath: string, env: NodeJS.ProcessEnv): AgentHandle {
  let stderr = '';
  const child = spawn(exePath, ['--config', configPath], {
    env,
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

test('Headlessで利用状況を収集して上位Hubへ転送する', async () => {
  test.setTimeout(90_000);
  const workDir = mkdtempSync(join(tmpdir(), 'headless-e2e-'));
  const hubData = join(workDir, 'hub-data');
  const agentData = join(workDir, 'agent-data');
  const { home, env: isolatedEnv } = localHome();
  const ext = process.platform === 'win32' ? '.exe' : '';
  const srcBin = resolve(process.cwd(), '..', 'bin', `token-dashboard-agent${ext}`);
  const tokscaleBin = resolve(process.cwd(), '..', 'bin', `tokscale${ext}`);
  const agentBin = join(workDir, `token-dashboard-agent${ext}`);
  const hubCfg = join(workDir, 'hub.json');
  const agentCfg = join(workDir, 'headless.json');
  const claudeLog = join(home, '.claude', 'projects', 'demo', 'session.jsonl');

  const hubIngestToken = 'e2e-headless-ingest-secret';
  const hubReadToken = 'e2e-headless-read-secret';

  const state: {
    hubUrl: string;
    hubProc: AgentHandle | null;
    agentProc: AgentHandle | null;
    stream: Subscription | null;
  } = { hubUrl: '', hubProc: null, agentProc: null, stream: null };

  try {
    await test.step('開始条件', async () => {
      expect(existsSync(srcBin)).toBe(true);
      expect(existsSync(tokscaleBin)).toBe(true);
      copyFileSync(srcBin, agentBin);

      mkdirSync(join(home, '.claude', 'projects', 'demo'), { recursive: true });
      writeFileSync(
        claudeLog,
        '{"type":"assistant","timestamp":"2026-12-11T10:00:00.000Z","message":{"id":"m1","model":"claude-sonnet-4-5-20250929","usage":{"input_tokens":100,"output_tokens":20,"cache_read_input_tokens":50,"cache_creation_input_tokens":10}}}\n',
      );

      const hubPort = await freePort();
      state.hubUrl = `http://127.0.0.1:${hubPort}`;
      writeFileSync(hubCfg, JSON.stringify({
        hubId: 'home-ubuntu',
        dataDir: hubData,
        hub: { enabled: true, listen: `127.0.0.1:${hubPort}` },
        collector: { enabled: false },
      }, null, 2));
      writeFileSync(agentCfg, JSON.stringify({
        nodeId: 'work-win-b',
        nodeName: 'Work Windows B',
        dataDir: agentData,
        hub: { enabled: false },
        collector: {
          enabled: true,
          collectLimits: false,
          tokscalePath: tokscaleBin,
          pollSeconds: 1,
        },
        upstream: { enabled: true, url: state.hubUrl },
      }, null, 2));

      state.hubProc = spawnAgent(agentBin, hubCfg, {
        ...process.env,
        TOKEN_DASHBOARD_INGEST_TOKEN: hubIngestToken,
        TOKEN_DASHBOARD_READ_TOKEN: hubReadToken,
      });
      await waitHealthz(state.hubUrl);
    });

    await test.step('手順1', async () => {
      state.stream = subscribe(state.hubUrl, hubReadToken);
      const initSnap = await state.stream.nextEvent(0);
      expect(initSnap.type).toBe('usage.snapshot');

      state.agentProc = spawnAgent(agentBin, agentCfg, {
        ...isolatedEnv,
        TOKEN_DASHBOARD_UPSTREAM_INGEST_TOKEN: hubIngestToken,
      });

      const nodeFile = join(hubData, 'hub', 'nodes', 'work-win-b.json');
      await expect.poll(() => existsSync(nodeFile), { timeout: 35_000 }).toBe(true);
      const saved = JSON.parse(readFileSync(nodeFile, 'utf8'));
      expect(saved.days['2026-12-11'].tokens.input).toBe(100);
      expect(saved.days['2026-12-11'].tokens.cacheRead).toBe(50);
      expect(saved.days['2026-12-11'].clients.claude.tokens.input).toBe(100);
      expect(saved.days['2026-12-11'].models['claude-sonnet-4-5'].tokens.input).toBe(100);
      expect(saved.via ?? []).toEqual([]);
      expect(saved.limits).toBeUndefined();

      await expect.poll(() =>
        state.stream!.events().some(e => e.type === 'usage.update' && e.payload.nodes.some(n => n.nodeId === 'work-win-b')),
      ).toBe(true);
    });

    await test.step('手順2', async () => {
      appendFileSync(
        claudeLog,
        '{"type":"assistant","timestamp":"2026-12-11T10:05:00.000Z","message":{"id":"m2","model":"claude-sonnet-4-5-20250929","usage":{"input_tokens":300,"output_tokens":40,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}}}\n',
      );

      const nodeFile = join(hubData, 'hub', 'nodes', 'work-win-b.json');
      await expect.poll(() => {
        const saved = JSON.parse(readFileSync(nodeFile, 'utf8'));
        return saved.days['2026-12-11']?.tokens?.input ?? 0;
      }, { timeout: 35_000 }).toBe(400);
    });

    await test.step('手順3', async () => {
      await state.agentProc!.stop();
      const stderr = state.agentProc!.stderr();
      state.agentProc = null;
      expect(stderr).not.toContain(hubIngestToken);
    });

    await test.step('受け入れ条件', async () => {
      const nodeFile = join(hubData, 'hub', 'nodes', 'work-win-b.json');
      const saved = JSON.parse(readFileSync(nodeFile, 'utf8'));
      expect(saved.days['2026-12-11'].tokens.input).toBe(400);
      expect(saved.days['2026-12-11'].tokens.output).toBe(60);
      expect(saved.days['2026-12-11'].clients.claude.tokens.input).toBe(400);
      expect(saved.days['2026-12-11'].models['claude-sonnet-4-5'].tokens.input).toBe(400);
      expect(saved.limits).toBeUndefined();
      expect(state.hubProc!.stderr()).not.toContain(hubIngestToken);
      expect(state.hubProc!.stderr()).not.toContain(hubReadToken);
    });
  } finally {
    if (state.stream) await state.stream.close();
    if (state.agentProc) await state.agentProc.stop();
    if (state.hubProc) await state.hubProc.stop();
    rmSync(workDir, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
    rmSync(home, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
  }
});
