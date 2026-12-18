import { useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import { ActionIcon, Loader } from '@mantine/core';
import type { Status } from '@bindings/token-monitor-turzx/internal/updates/models';
import type { useUpdates } from '../../features/updates/queries';
import { publicError } from '../../shared/errors';
import { useExit } from '../../shared/ExitContext';
import styles from './UpdateFooter.module.css';

const ready: Status = {
  configured: true, available: true, version: '2.0.9', phase: 'ready', notes: '', downloaded: 0, total: 0,
};

function icon(path: string) {
  return <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor"
    strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden><path d={path} /></svg>;
}

export function MockUpdateFooter({ version }: { version: string }) {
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
  return <Footer installed={installed} status={status} checking={action.isPending && action.variables === 'check'}
    applying={action.isPending && action.variables === 'apply'} onCheck={() => action.mutate('check')} onApply={() => action.mutate('apply')} />;
}

export function UpdateFooter({ version, updates, desktop }: {
  version: string; updates: ReturnType<typeof useUpdates>; desktop: boolean;
}) {
  const { status, check, apply, network, begin, startingDevice } = updates;
  const phase = status.data?.phase;
  const checking = check.isPending || phase === 'checking' || phase === 'downloading' ||
    (phase === 'checked' && !!status.data?.available);
  const untrusted = phase === 'untrusted' || (apply.error && publicError(apply.error).code === 'UPDATE_UNTRUSTED');
  const error = untrusted ? 'The update could not be verified. Checks run at startup and every 6 hours.'
    : apply.isError ? 'Could not apply the update.'
    : check.isError || status.isError ? 'Could not check for updates.' : undefined;
  return <Footer installed={version} status={status.data} checking={checking} error={error}
    applying={apply.isPending || phase === 'handed-off'} blocked={network.data?.job?.running || begin.isPending || startingDevice}
    onCheck={desktop ? () => { apply.reset(); check.mutate(); } : undefined}
    onApply={() => { check.reset(); apply.mutate(); }} />;
}

function Footer({ installed, status, checking, applying, blocked, error, onCheck, onApply }: {
  installed: string; status?: Status; checking: boolean; applying: boolean; blocked?: boolean;
  error?: string; onCheck?: () => void; onApply: () => void;
}) {
  const { dirty } = useExit();
  const failure = error ?? (status?.phase === 'failed' ? 'Could not check for updates.' : undefined);
  const showButton = status && (applying || (status.available && status.phase === 'ready'));
  return <div className={styles.footer}>
    <div className={styles.row}>
      <span>Version {installed}</span>
      {onCheck && <ActionIcon variant="subtle" color="gray" size={28} radius={7} aria-label="Check for updates"
        title="Check for updates" loading={checking} disabled={checking || applying || blocked} onClick={onCheck}>
        {icon('M21 12a9 9 0 1 1-2.64-6.36L21 8M21 3v5h-5')}
      </ActionIcon>}
    </div>
    <div className={styles.result} aria-live="polite">
      {checking ? 'Checking for updates…' : showButton ?
        <button type="button" disabled={applying || dirty || blocked} onClick={onApply}
          title={dirty ? 'Save or discard your changes before updating.' : 'Update this PC · Only Token Dashboard will restart.'}>
          {applying ? <><Loader size={14} color="currentColor" />Updating to v{status.version}…</>
            : <>{icon('M12 15V3m-5 7 5 5 5-5M4 16v4h16v-4')}Update to v{status.version}</>}
        </button>
        : failure ? <span role="alert" className={styles.error}>{failure}</span>
        : status?.phase === 'checked' && <>{icon('M5 12l4 4L19 6')}Up to date</>}
    </div>
    {showButton && !checking && !applying && failure && <div role="alert" className={styles.error}>{failure}</div>}
  </div>;
}
