import { useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import { ActionIcon, Loader } from '@mantine/core';
import type { Status } from '@bindings/token-monitor-turzx/internal/updates/models';
import { useExit } from '../../shared/ExitContext';
import styles from './UpdateFooter.module.css';

const ready: Status = {
  configured: true, available: true, version: '2.0.9', phase: 'ready', notes: '', downloaded: 0, total: 0,
};

function icon(path: string) {
  return <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor"
    strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden><path d={path} /></svg>;
}

export function UpdateFooter({ version }: { version: string }) {
  const { dirty } = useExit();
  const [installed, setInstalled] = useState(version);
  const [status, setStatus] = useState<Status>(() => {
    const start = new URLSearchParams(location.search).get('update');
    if (start === 'idle' || start === 'failed') return { ...ready, available: false, phase: start };
    return ready;
  });
  // Preview only. No installer, update check or application restart.
  const action = useMutation({
    mutationFn: async (operation: 'check' | 'apply') => {
      await new Promise(resolve => setTimeout(resolve, operation === 'check' ? 1100 : 2000));
      if (operation === 'apply') setInstalled(ready.version);
      setStatus(operation === 'apply' || installed === ready.version
        ? { ...ready, phase: 'checked', available: false } : ready);
    },
  });
  const checking = action.isPending && action.variables === 'check';
  const applying = action.isPending && action.variables === 'apply';
  return <div className={styles.footer}>
    <div className={styles.row}>
      <span>Version {installed}</span>
      <ActionIcon variant="subtle" color="gray" size={28} radius={7} aria-label="Check for updates"
        title="Check for updates" loading={checking} disabled={action.isPending} onClick={() => action.mutate('check')}>
        {icon('M21 12a9 9 0 1 1-2.64-6.36L21 8M21 3v5h-5')}
      </ActionIcon>
    </div>
    <div className={styles.result} aria-live="polite">
      {checking ? 'Checking for updates…' : status.available ?
        <button type="button" disabled={applying || dirty} onClick={() => action.mutate('apply')}
          title={dirty ? 'Save or discard your changes before updating.' : 'Update this PC · Only Token Dashboard will restart.'}>
          {applying ? <><Loader size={14} color="currentColor" />Updating to v{status.version}…</>
            : <>{icon('M12 15V3m-5 7 5 5 5-5M4 16v4h16v-4')}Update to v{status.version}</>}
        </button>
        : status.phase === 'failed' ? <span className={styles.error}>Could not check for updates.</span>
        : status.phase === 'checked' && <>{icon('M5 12l4 4L19 6')}Up to date</>}
    </div>
  </div>;
}
