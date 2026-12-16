import { createServer, type IncomingHttpHeaders } from 'node:http';
import WebSocket, { WebSocketServer } from 'ws';
import type { AddressInfo } from 'node:net';

interface LegacyPeriod {
  totalTokens?: number;
  costUsd?: number;
  clients?: Record<string, number>;
  clientCosts?: Record<string, number>;
}

interface LegacyStats {
  periods?: {
    today?: LegacyPeriod;
    month?: LegacyPeriod;
    allTime?: LegacyPeriod;
  };
  limits?: {
    providers?: unknown[];
  };
}

function localDateStrings(now: Date) {
  const y = now.getFullYear();
  const m = String(now.getMonth() + 1).padStart(2, '0');
  const d = String(now.getDate()).padStart(2, '0');
  const today = `${y}-${m}-${d}`;
  const monthOther = d === '01' ? `${y}-${m}-02` : `${y}-${m}-01`;
  const allOther = `${y - 1}-01-01`;
  return { today, monthOther, allOther };
}

function buildClientsMap(clients?: Record<string, number>, costs?: Record<string, number>) {
  if (!clients && !costs) return undefined;
  const keys = new Set([...Object.keys(clients ?? {}), ...Object.keys(costs ?? {})]);
  if (keys.size === 0) return undefined;
  const out: Record<string, { tokens: { input: number; output: number; cacheRead: number; cacheWrite: number; reasoning: number }; costUsd: number }> = {};
  for (const k of keys) {
    out[k] = {
      tokens: { input: Math.max(0, clients?.[k] ?? 0), output: 0, cacheRead: 0, cacheWrite: 0, reasoning: 0 },
      costUsd: Math.max(0, costs?.[k] ?? 0),
    };
  }
  return out;
}

function diffRecord(hi?: Record<string, number>, lo?: Record<string, number>) {
  if (!hi && !lo) return undefined;
  const out: Record<string, number> = {};
  for (const k of new Set([...Object.keys(hi ?? {}), ...Object.keys(lo ?? {})])) {
    const v = (hi?.[k] ?? 0) - (lo?.[k] ?? 0);
    if (v > 0) out[k] = v;
  }
  return Object.keys(out).length > 0 ? out : undefined;
}

function toV1Snapshot(stats: LegacyStats) {
  const now = new Date();
  const { today, monthOther, allOther } = localDateStrings(now);
  const t = stats.periods?.today ?? {};
  const m = stats.periods?.month ?? t;
  const a = stats.periods?.allTime ?? m;

  const days: Record<string, unknown> = {};
  days[today] = {
    tokens: { input: Math.max(0, t.totalTokens ?? 0), output: 0, cacheRead: 0, cacheWrite: 0, reasoning: 0 },
    costUsd: Math.max(0, t.costUsd ?? 0),
    clients: buildClientsMap(t.clients, t.clientCosts),
  };

  const monthTokens = Math.max(0, (m.totalTokens ?? 0) - (t.totalTokens ?? 0));
  const monthCost = Math.max(0, (m.costUsd ?? 0) - (t.costUsd ?? 0));
  const monthClients = buildClientsMap(diffRecord(m.clients, t.clients), diffRecord(m.clientCosts, t.clientCosts));
  if (monthTokens > 0 || monthCost > 0 || monthClients) {
    days[monthOther] = {
      tokens: { input: monthTokens, output: 0, cacheRead: 0, cacheWrite: 0, reasoning: 0 },
      costUsd: monthCost,
      clients: monthClients,
    };
  }

  const allTokens = Math.max(0, (a.totalTokens ?? 0) - (m.totalTokens ?? 0));
  const allCost = Math.max(0, (a.costUsd ?? 0) - (m.costUsd ?? 0));
  const allClients = buildClientsMap(diffRecord(a.clients, m.clients), diffRecord(a.clientCosts, m.clientCosts));
  if (allTokens > 0 || allCost > 0 || allClients) {
    days[allOther] = {
      tokens: { input: allTokens, output: 0, cacheRead: 0, cacheWrite: 0, reasoning: 0 },
      costUsd: allCost,
      clients: allClients,
    };
  }

  const iso = now.toISOString();
  const limits = { providers: stats.limits?.providers ?? [] };
  return {
    hubId: 'test-hub',
    generatedAt: iso,
    nodes: [{
      schemaVersion: 1,
      nodeId: 'test-node',
      nodeName: 'Test Node',
      updatedAt: iso,
      lastSeenAt: iso,
      days,
      limitsUpdatedAt: iso,
      limits,
    }],
    limits,
  };
}

// A controllable parent for the desktop's shared upload and display connection.
export async function startHub() {
  const streams = new Set<WebSocket>();
  const requests: { path: string; headers: IncomingHttpHeaders }[] = [];
  const server = createServer((req, res) => {
    if (req.url === '/healthz') {
      res.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify({ status: 'ok', hubId: 'test-hub' }));
    } else res.writeHead(404).end();
  });
  const sockets = new WebSocketServer({ server, path: '/api/v1/ws' });
  sockets.on('connection', (socket, req) => {
    requests.push({ path: req.url ?? '', headers: req.headers });
    const read = !!req.headers.authorization;
    const send = !!req.headers['x-ingest-authorization'];
    socket.send(JSON.stringify({ type: 'session.ready', payload: { read, send } }));
    if (read) streams.add(socket);
    socket.on('close', () => streams.delete(socket));
    socket.on('message', data => {
      const msg = JSON.parse(data.toString());
      if (msg.type === 'usage.push' && send) {
        socket.send(JSON.stringify({ type: 'usage.result', id: msg.id, payload: { code: 'accepted' } }));
      }
    });
  });
  await new Promise<void>(done => server.listen(0, '127.0.0.1', done));
  function emit(event: string, payload: unknown) {
    const data = JSON.stringify({ type: 'usage.' + event, payload });
    for (const socket of streams) socket.send(data);
  }
  return {
    url: `http://127.0.0.1:${(server.address() as AddressInfo).port}`,
    requests,
    get readRequests() { return requests.filter(r => r.headers.authorization); },
    streams: () => streams.size,
    send(_type: 'snapshot' | 'stats', stats: unknown) {
      emit('snapshot', toV1Snapshot((stats ?? {}) as LegacyStats));
    },
    sendV1(event: 'snapshot' | 'update', payload: unknown) { emit(event, payload); },
    close: () => new Promise<void>(done => {
      for (const socket of sockets.clients) socket.terminate();
      sockets.close();
      server.close(() => done());
    }),
  };
}
