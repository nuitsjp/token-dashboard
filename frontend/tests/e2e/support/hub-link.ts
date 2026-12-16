import WebSocket from 'ws';
import { expect } from '@playwright/test';

interface UsageEvent {
  type: string;
  payload: {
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

export function subscribe(base: string, readToken: string, ingestToken?: string) {
  const socket = new WebSocket(base + '/api/v1/ws', { headers: {
    Authorization: 'Bearer ' + readToken,
    ...(ingestToken && { 'X-Ingest-Authorization': 'Bearer ' + ingestToken }),
  } });
  const receipts = new Map<string, string>();
  const events: UsageEvent[] = [];
  let error: Error | undefined;
  socket.on('error', err => { error = err; });
  socket.on('message', data => {
    const m = JSON.parse(data.toString());
    if (m.type === 'usage.result') receipts.set(m.id, m.payload.code);
    else if (m.type === 'usage.snapshot' || m.type === 'usage.update') events.push(m);
  });
  return {
    events: () => events,
    async push(id: string, payload: unknown) {
      socket.send(JSON.stringify({ type: 'usage.push', id, payload }));
      await expect.poll(() => receipts.get(id)).toBeDefined();
      return receipts.get(id);
    },
    async nextEvent(index: number, timeout = 10_000) {
      await expect.poll(() => {
        if (error) throw error;
        return events.length;
      }, { timeout }).toBeGreaterThan(index);
      return events[index];
    },
    close() { socket.terminate(); },
  };
}

export type Subscription = ReturnType<typeof subscribe>;

export function push(base: string, token: string, payload: unknown): Promise<string> {
  const socket = new WebSocket(base + '/api/v1/ws', { headers: { 'X-Ingest-Authorization': 'Bearer ' + token } });
  return new Promise<string>((resolve, reject) => {
    socket.on('error', reject);
    socket.on('close', () => reject(new Error('Hub disconnected without a receipt')));
    socket.on('message', data => {
      const m = JSON.parse(data.toString());
      if (m.type === 'session.ready') socket.send(JSON.stringify({ type: 'usage.push', id: '1', payload }));
      if (m.type === 'usage.result' && m.id === '1') resolve(m.payload.code);
    });
  }).finally(() => socket.terminate());
}

export function rejectedStatus(base: string, header: string): Promise<number> {
  const socket = new WebSocket(base + '/api/v1/ws', { headers: { [header]: 'Bearer wrong-token' } });
  return new Promise<number>((resolve, reject) => {
    socket.on('error', reject);
    socket.on('open', () => reject(new Error('Unauthorized connection accepted')));
    socket.on('unexpected-response', (_, response) => {
      response.resume();
      resolve(response.statusCode!);
    });
  }).finally(() => socket.terminate());
}
