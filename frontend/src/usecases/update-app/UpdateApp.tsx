import { useState } from 'react';
import { Button, Card, Group, Modal, Stack, Text, Title } from '@mantine/core';
import type { Device, Overview } from '@bindings/token-monitor-turzx/internal/fleet/models';
import { useUpdates } from '../../features/updates/queries';
import { ErrorNotice } from '../../shared/ErrorNotice';
import { useExit } from '../../shared/ExitContext';
import { publicError } from '../../shared/errors';
import styles from './UpdateApp.module.css';

const labels: Record<string, string> = {
  ready: 'Will restart', current: 'Up to date', newer: 'Newer version', disabled: 'Not allowed',
  offline: 'Offline', unsupported: 'Unsupported', conflict: 'Duplicate ID',
  queued: 'Waiting', updating: 'Updating', updated: 'Updated', failed: 'Update failed',
  unconfirmed: 'Not confirmed', disconnected: 'Disconnected', interrupted: 'Interrupted',
};

function DeviceList({ devices, localId, target }: { devices: Device[]; localId: string; target?: string }) {
  return <ul className={styles.list} aria-label="Device updates">
    {devices.map(device => <li className={styles.device} key={device.id}>
      <div className={styles.identity}>
        <Text size="sm" fw={600}>{device.name}{device.id === localId && <span className={styles.local}>This PC</span>}</Text>
        <Text size="xs" c="dimmed">{device.role}{device.version && ' · v' + device.version}{device.state === 'updated' && target && ' → v' + target}</Text>
      </div>
      <span className={styles.state} data-state={device.state}>{labels[device.state]}</span>
    </li>)}
  </ul>;
}

function countDevices(count: number) {
  return count + (count === 1 ? ' device' : ' devices');
}

export function UpdateApp() {
  const { status, apply, network, begin, startingDevice } = useUpdates();
  const { dirty } = useExit();
  const [review, setReview] = useState<Overview | null>(null);
  const [results, setResults] = useState(false);
  const [dismissed, setDismissed] = useState('');
  const local = status.data;
  const ready = local?.available && local.phase === 'ready';
  const untrusted = local?.available && local.phase === 'untrusted';
  const view = network.data;
  const job = view?.job;
  const active = job?.running;
  const showJob = job && (active || (job.id !== dismissed && (!view?.version || job.version === view.version)));
  const canReview = view?.access === 'admin' && view.version && !!view.devices?.length;
  const otherUpdates = canReview && view.devices?.some(d => d.state === 'ready' && d.id !== view.localId);
  const targets = review?.devices?.filter(d => d.state === 'ready') ?? [];
  const excluded = review?.devices?.filter(d => d.state !== 'ready') ?? [];
  const changed = !!review && (network.isError || review.plan !== view?.plan || review.version !== view.version || !canReview);
  if (!ready && !untrusted && !otherUpdates && !showJob && !review && !results) return null;

  function openReview() {
    begin.reset();
    setResults(false);
    setReview(view ?? null);
  }

  return <Card component="section" aria-label="Updates" withBorder padding="sm" px="md">
    <Group justify="space-between" gap="sm">
      <div>
        {showJob
          ? <Text fw={600} role="status">{active ? 'Updating devices' : 'Update results'} · v{job.version}</Text>
          : untrusted
            ? <Text c="red" role="alert">The update could not be verified. Checks run at startup and every 6 hours.</Text>
            : <Text fw={600}>{ready ? 'Version ' + local.version + ' is ready to install.' : 'Version ' + view?.version + ' is available for other devices.'}</Text>}
        {ready && !active && <Text size="sm" c="dimmed">Updating this PC restarts only Token Dashboard.</Text>}
        {dirty && <Text size="sm" c="yellow">Save or discard your changes before updating.</Text>}
        {!showJob && ready && view && view.access !== 'admin' && view.access !== 'local' &&
          <Text size="sm" c="dimmed">{view.access === 'offline' ? 'Hub disconnected.' : 'To update all devices, set the update token in Connection.'}</Text>}
      </div>
      <Group gap="xs">
        {!active && ready && <Button disabled={dirty || begin.isPending || startingDevice} loading={apply.isPending} onClick={() => apply.mutate()}>Update this PC</Button>}
        {showJob
          ? <Button variant="default" onClick={() => setResults(true)}>{active ? 'View progress' : 'View results'}</Button>
          : canReview && <Button variant="default" disabled={apply.isPending || startingDevice} onClick={openReview}>Review all devices</Button>}
      </Group>
    </Group>
    {apply.error && publicError(apply.error).code !== 'UPDATE_UNTRUSTED' && <ErrorNotice error={apply.error} />}
    <Modal opened={!!review} onClose={() => { if (!begin.isPending) setReview(null); }} centered size="lg"
      title={<Title order={4}>Review all devices · v{review?.version}</Title>}>
      {review && <Stack gap="sm">
        <Text size="sm">Only Token Dashboard will restart on {countDevices(targets.length)}.</Text>
        <div className={styles.scroll} tabIndex={0}>
          <DeviceList devices={targets} localId={review.localId} />
          {!!excluded.length && <><Text size="sm" fw={600} mt="md" mb="xs">Skipped ({excluded.length})</Text>
            <DeviceList devices={excluded} localId={review.localId} /></>}
        </div>
        {changed && <Text size="sm" role="alert" c="yellow">The device list changed. Review it again before updating.</Text>}
        {begin.error && <Text size="sm" role="alert" c="yellow">Could not confirm the update request. Check the Hub and review the devices again.</Text>}
        <Group justify="flex-end" gap="xs">
          <Button variant="default" data-autofocus disabled={begin.isPending} onClick={() => setReview(null)}>Cancel</Button>
          {changed || begin.error
            ? <Button disabled={!canReview || network.isError} onClick={openReview}>Review again</Button>
            : <Button loading={begin.isPending} disabled={dirty || !targets.length || active}
              onClick={() => begin.mutate(review.plan, { onSuccess: () => { setReview(null); setResults(true); } })}>
              Update and restart on {countDevices(targets.length)}
            </Button>}
        </Group>
      </Stack>}
    </Modal>
    <Modal opened={results && !!job} centered size="lg" onClose={() => setResults(false)}
      title={<Title order={4}>{active ? 'Updating devices' : 'Update results'} · v{job?.version}</Title>}>
      {job && <Stack gap="sm">
        <Text size="sm" role="status">{countDevices((job.devices ?? []).filter(d => d.state === 'updated').length)} updated.
          {active && ' Waiting for devices to reconnect on the new version.'}</Text>
        <div className={styles.scroll} tabIndex={0}><DeviceList devices={job.devices ?? []} localId={view.localId} target={job.version} /></div>
        <Group justify="flex-end" gap="xs">
          <Button variant="default" onClick={() => { setResults(false); if (!active) setDismissed(job.id); }}>{active ? 'Close' : 'Dismiss'}</Button>
          {!active && canReview && view.devices?.some(d => d.state === 'ready') &&
            <Button onClick={openReview}>Review all devices</Button>}
        </Group>
      </Stack>}
    </Modal>
  </Card>;
}
