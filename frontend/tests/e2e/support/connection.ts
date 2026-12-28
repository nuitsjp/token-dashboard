import WebSocket from 'ws';

export const ingest = 'remote-cfg-e2e-ingest';
export const read = 'remote-cfg-e2e-read';

export async function wailsCall<T>(baseUrl: string, methodName: string, args: unknown[] = []): Promise<T> {
  const res = await fetch(baseUrl + '/wails/runtime', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'x-wails-client-id': 'e2e-seed' },
    body: JSON.stringify({ object: 0, method: 0, args: { 'call-id': crypto.randomUUID(), methodName, args } }),
  });
  if (!res.ok) throw new Error(`${methodName} failed: ${res.status} ${await res.text()}`);
  return res.json() as Promise<T>;
}

export async function pushUsage(hubUrl: string, nodes: unknown[]) {
  await new Promise<void>((accept, reject) => {
    const ws = new WebSocket(hubUrl + '/api/v1/ws', { headers: { 'X-Ingest-Authorization': 'Bearer ' + ingest } });
    ws.on('error', reject);
    ws.on('message', raw => {
      const msg = JSON.parse(raw.toString());
      if (msg.type === 'session.ready') {
        ws.send(JSON.stringify({ type: 'usage.push', id: 'seed-1', payload: { nodes } }));
      } else if (msg.type === 'usage.result' && msg.id === 'seed-1') {
        ws.close();
        if (msg.payload.code === 'accepted') accept();
        else reject(new Error(msg.payload.code));
      }
    });
  });
}
