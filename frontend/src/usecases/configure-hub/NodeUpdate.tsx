import { useState } from 'react';
import { Button, Group, Modal, Text } from '@mantine/core';
import type { Device, Overview } from '@bindings/token-monitor-turzx/internal/fleet/models';
import type { GraphNode } from './connectionGraph';
import styles from './ConnectionFlow.module.css';

type NodeVersion = Pick<Device, 'id' | 'version' | 'state' | 'instance'> & { plan: string };

const failures: Record<string, string> = {
  failed: 'The device could not accept or apply the update. Check its connection and logs.',
  interrupted: 'The Hub stopped before the update finished.',
  disconnected: 'The device disconnected before the update started.',
  unconfirmed: 'The device did not report the new version within 10 minutes.',
};

function indexDevices(devices?: Device[] | null) {
  if (!devices?.length) return;
  const byId = new Map<string, Device>();
  for (let i = 0; i < devices.length; i++) {
    const device = devices[i];
    if (!byId.has(device.id)) byId.set(device.id, device);
  }
  return byId;
}

export function nodeVersions(nodes: GraphNode[], view?: Overview) {
  const devices = indexDevices(view?.devices);
  const results = indexDevices(view?.job?.devices);
  return nodes.map(item => {
    const id = item.local ? view?.localId : item.remote?.id ?? item.targetId;
    return nodeVersion(item, view, id, id ? devices?.get(id) : undefined, id ? results?.get(id) : undefined);
  });
}

function nodeVersion(item: GraphNode, view?: Overview, id?: string, device?: Device, result?: Device) {
  const job = view?.job;
  const current = device?.version || item.version;
  const canUpdate = device?.state === 'ready' && item.status !== 'offline';
  let state = canUpdate ? 'ready' : '';
  let reason = '';
  if (result && job && (job.running || job.version === view?.version || !view?.version)) {
    if (result.state === 'queued' || result.state === 'updating') {
      state = device?.state === 'offline' ? 'restarting' : 'updating';
    } else if (result.state === 'updated' && current === job.version) {
      state = 'updated';
    } else if (Object.hasOwn(failures, result.state) && current === result.version) {
      state = result.state === 'unconfirmed' ? 'unconfirmed' : 'failed';
      reason = failures[result.state];
    }
  }
  return { id: id ?? '', version: current ?? '', state, reason, instance: device?.instance ?? '',
    plan: view?.plan ?? '', target: canUpdate ? view?.version ?? '' : '' };
}

export function NodeUpdate({ name, device, busy, start }: {
  name: string; device: ReturnType<typeof nodeVersion>; busy: boolean;
  start: (device: NodeVersion, target: string) => void;
}) {
  const [review, setReview] = useState<NodeVersion & { target: string }>();
  const [opened, setOpened] = useState(false);
  const { target, state } = device;
  const version = device.version ? 'v' + device.version : 'Unknown';
  const failed = state === 'failed';
  const ready = device.version && target && (state === 'ready' || failed || state === 'unconfirmed');
  const changed = review && (!ready || busy || review.plan !== device.plan || review.instance !== device.instance ||
    review.id !== device.id || review.version !== device.version || review.target !== target);
  const status = state === 'updating' ? 'Updating…' : state === 'restarting' ? 'Restarting…' :
    state === 'updated' ? 'Updated' : '';
  const error = failed ? 'Update failed' : state === 'unconfirmed' ? 'Unconfirmed' : '';
  const label = version + (ready && !error ? ' → v' + target : '');
  const close = () => setOpened(false);
  return <div className={styles.version} data-error={!!error} aria-live="polite">
    <span title={label}>{label}{error && <small>{error}</small>}</span>
    {status && <strong>{status}</strong>}
    {ready && <button type="button" disabled={busy} aria-label={(error ? 'Retry ' : 'Update ') + name}
      onClick={() => { setReview({ ...device, target }); setOpened(true); }}>{error ? 'Retry' : 'Update'}</button>}
    {review && <Modal opened={opened} onClose={close} onExitTransitionEnd={() => setReview(undefined)}
      centered size="sm" title="Update one device">
        <Text fw={600}>{name} · v{review.version} → v{review.target}</Text>
        <Text size="sm" mt="xs">Only Token Dashboard on this device will restart. Other devices will stay on their current versions.</Text>
        {changed && <Text c="red">Device or update changed. Review again.</Text>}
        <Group justify="flex-end" mt="lg">
          <Button variant="default" onClick={close}>Cancel</Button>
          <Button disabled={!opened || changed} onClick={() => { close(); start(review, review.target); }}>Update</Button>
        </Group>
    </Modal>}
  </div>;
}
