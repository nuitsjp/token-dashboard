export interface Device {
  id: string;
  name: string;
  role: string;
  version: string;
  state: string;
}
export interface Job {
  id: string;
  version: string;
  running: boolean;
  devices: Device[];
}
export interface Overview {
  localId: string;
  access: string;
  version: string;
  plan: string;
  devices: Device[];
  job?: Job;
}

// The mock supplies the same view as the update service without launching an installer.
const devices: Device[] = [
  { id: '1', name: 'Studio PC', role: 'Desktop', version: '1.9.0', state: 'ready' },
  { id: '2', name: 'Tokyo office', role: 'Relay Hub', version: '1.9.0', state: 'ready' },
  { id: '3', name: 'Home server', role: 'Hub', version: '1.9.0', state: 'ready' },
  { id: '4', name: 'Notebook', role: 'Desktop', version: '1.9.0', state: 'offline' },
  { id: '5', name: 'Build agent', role: 'Agent', version: '2.0.0', state: 'current' },
  { id: '6', name: 'Lab machine', role: 'Agent', version: '1.9.0', state: 'disabled' },
];
let job: Job | undefined;
export async function overview(): Promise<Overview> {
  return { localId: '1', access: 'admin', version: '2.0.0', plan: 'preview', devices, job };
}
export async function start(plan: string) {
  job = { id: plan, version: '2.0.0', running: true, devices: devices.map(d => d.state === 'ready' ?
    { ...d, state: d.id === '1' ? 'updating' : 'queued' } : d) };
  setTimeout(() => {
    job = { id: plan, version: '2.0.0', running: false, devices: devices.map(d => d.state === 'ready' ?
      { ...d, state: d.id === '2' ? 'failed' : 'updated' } : d) };
  }, 4000);
}
