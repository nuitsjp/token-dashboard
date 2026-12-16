import type { RefObject } from 'react';
import type { Connection } from '@bindings/token-monitor-turzx/internal/usage/models';
import type { Draft } from './SettingsDraft';
import styles from './ConnectionFlow.module.css';

const paths = {
  replay: 'M4 10a8 8 0 1 1 1 7M3 4v6h6',
  ok: 'm5 12 4 4L19 6',
  error: 'M12 6v7m0 4v.1',
  wait: 'M12 6v6l4 2',
};

function Icon({ name, size = 18 }: { name: keyof typeof paths; size?: number }) {
  return <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7"
    strokeLinecap="round" strokeLinejoin="round" aria-hidden><path d={paths[name]} /></svg>;
}

type Result = boolean | null | undefined;

function Status({ ok, success, failure, pending }: { ok: Result; success: string; failure: string; pending: string }) {
  const state = ok == null ? 'wait' : ok ? 'ok' : 'error';
  return <span className={styles.status} data-state={state}>
    <Icon name={state} size={15} />{ok == null ? pending : ok ? success : failure}
  </span>;
}

export function ReplayFlow({ map }: { map: RefObject<HTMLDivElement | null> }) {
  function replay() {
    // Reduced motion pauses automatic travel. Explicit playback is still available.
    for (const animation of map.current?.getAnimations({ subtree: true }) ?? []) {
      if (!(animation instanceof CSSAnimation)) continue;
      animation.currentTime = 0;
      animation.play();
    }
  }
  return <button type="button" className={styles.replay} onClick={replay}><Icon name="replay" size={16} />Replay flow</button>;
}

export function ConnectionStatus({ draft, data, failed }: {
  draft: Draft; data?: Connection; failed: boolean;
}) {
  const { hubEnabled: host, upstreamEnabled: send, collectorEnabled: collect } = draft;
  const remote = draft.source === 'Hub';
  return <div className={styles.results} role="status">
    {draft.connectionDirty ? <span>{!draft.displayEnabled && draft.saved.roles?.displayEnabled
      ? 'Saving will turn off Display. Dashboard and Mini mode will stop showing usage.'
      : 'Preview only. Save to apply these changes.'}</span>
      : failed ? <span className={styles.error}>Connection status unavailable</span>
      : <>
        {!draft.displayEnabled && (collect || host) && <span>Display off</span>}
        {draft.displayEnabled && <Status ok={data?.readOK}
          success={remote ? 'Receiving from Hub' : host ? 'Showing Hub data' : 'Reading this PC'}
          failure={remote || host ? 'Hub read failed' : 'Local read failed'}
          pending={remote ? 'Connecting to Hub' : host ? 'Waiting for devices' : 'Reading usage'} />}
        {host && <Status ok={data?.listenOK} success="Listening" failure="Cannot start Hub" pending="Starting Hub" />}
        {(send || host || !draft.displayEnabled) && collect &&
          <Status ok={data?.collectOK} success="Collected" failure="Collection failed" pending="Collecting" />}
        {send && <Status ok={data?.sendOK} success="Last send succeeded" failure="Send failed" pending="Waiting to send" />}
        {!host && !collect && !draft.displayEnabled && <span>No active roles</span>}
      </>}
  </div>;
}
