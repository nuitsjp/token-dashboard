import { useState } from 'react';
import { Button, Group, Modal, Text } from '@mantine/core';
import type { Device } from '@bindings/token-monitor-turzx/internal/fleet/models';
import styles from './ConnectionFlow.module.css';

export type NodeVersion = Pick<Device, 'id' | 'version' | 'state' | 'instance'>;

export function NodeUpdate({ name, device, target, busy, start }: {
  name: string; device?: NodeVersion; target: string; busy: boolean;
  start: (device: NodeVersion, target: string) => void;
}) {
  const [review, setReview] = useState<NodeVersion & { target: string }>();
  const version = device?.version ? 'v' + device.version : 'Unknown';
  const state = device?.state;
  const failed = state === 'failed';
  const ready = device?.version && target && (state === 'ready' || failed || state === 'unconfirmed');
  const changed = review && (!ready || busy || review.instance !== device?.instance ||
    review.id !== device?.id || review.version !== device?.version || review.target !== target);
  const status = state === 'updating' ? 'Updating…' : state === 'restarting' ? 'Restarting…' :
    state === 'updated' ? 'Updated' : '';
  const error = failed ? 'Update failed' : state === 'unconfirmed' ? 'Unconfirmed' : '';
  const label = version + (ready && !error ? ' → v' + target : '');
  const close = () => setReview(undefined);
  return <div className={styles.version} data-error={!!error} aria-live="polite">
    <span title={label}>{label}{error && <small>{error}</small>}</span>
    {status && <strong>{status}</strong>}
    {ready && device && <button type="button" disabled={busy} aria-label={(error ? 'Retry ' : 'Update ') + name}
      onClick={() => setReview({ ...device, target })}>{error ? 'Retry' : 'Update'}</button>}
    <Modal opened={!!review} onClose={close} centered size="sm" title="Update one device">
      {review && <>
        <Text fw={600}>{name} · v{review.version} → v{review.target}</Text>
        <Text size="sm" mt="xs">Only this device will restart. Other devices will stay on their current versions.</Text>
        {changed && <Text c="red">Device or update changed. Review again.</Text>}
        <Group justify="flex-end" mt="lg">
          <Button variant="default" onClick={close}>Cancel</Button>
          <Button disabled={changed} onClick={() => { close(); start(review, review.target); }}>Update</Button>
        </Group>
      </>}
    </Modal>
  </div>;
}
