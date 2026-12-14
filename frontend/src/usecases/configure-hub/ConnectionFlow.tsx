import { useRef } from 'react';
import { useConnection } from '../../features/analytics/queries';
import { SwitchButton } from '../../shared/SwitchButton';
import type { Draft } from './SettingsDraft';
import { connectionGraph, type EditTarget } from './connectionGraph';
import { NetworkMap } from './NetworkMap';
import styles from './ConnectionFlow.module.css';

const paths = {
  pc: 'M4 4h16v13H4zM2 20h20M8 13v-2m4 2V8m4 5v-3',
  devices: 'M3 16V4h15v3M3 16h8M1 19h10M14 10h8v10h-8zM17 17h2',
  hub: 'M3 3h18v7H3zM3 14h18v7H3zM7 6.5h.2M7 17.5h.2M12 6.5h5m-5 11h5',
  replay: 'M4 10a8 8 0 1 1 1 7M3 4v6h6',
  ok: 'm5 12 4 4L19 6',
  error: 'M12 6v7m0 4v.1',
  wait: 'M12 6v6l4 2',
  send: 'M12 16V3m-5 5 5-5 5 5M4 14v6h16v-6',
};

function Icon({ name, size = 18 }: { name: keyof typeof paths; size?: number }) {
  return <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7"
    strokeLinecap="round" strokeLinejoin="round" aria-hidden><path d={paths[name]} /></svg>;
}

type Edit = (target: EditTarget) => void;
type Result = boolean | null | undefined;

function Status({ ok, success, failure, pending }: { ok: Result; success: string; failure: string; pending: string }) {
  const state = ok == null ? 'wait' : ok ? 'ok' : 'error';
  return <span className={styles.status} data-state={state}>
    <Icon name={state} size={15} />{ok == null ? pending : ok ? success : failure}
  </span>;
}

function flowDescription(draft: Draft) {
  if (draft.source === 'Hub') {
    if (!draft.upstreamEnabled) return 'Show the Hub total without sending usage.';
    return draft.sameHub ? 'Send usage and show the Hub total.' : 'Read from one Hub and send to another.';
  }
  if (draft.hubEnabled) return draft.upstreamEnabled
    ? 'Show the built-in Hub total and forward it.' : 'Show usage collected by this PC’s Hub.';
  return draft.upstreamEnabled
    ? 'Send usage to the Hub and show only this PC.' : 'Only this PC. Nothing is sent to a Hub.';
}

export function ReplayFlow({ map }: { map: React.RefObject<HTMLDivElement | null> }) {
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

export function ConnectionFlow({ draft, onEdit }: { draft: Draft; onEdit: Edit }) {
  const { connectionDirty: preview, hubEnabled: host, upstreamEnabled: send, collectorEnabled: collect } = draft;
  const query = useConnection(draft.saved.generation, !preview);
  const data = !preview && !query.isError && query.data?.source === draft.source ? query.data : undefined;
  const map = useRef<HTMLDivElement>(null);
  const remote = draft.source === 'Hub';
  const localLabel = host ? 'Built-in Hub' : 'This PC only';
  const sending = host ? 'Forward to an upstream Hub' : !collect ? 'Forward stored usage' : 'Send this PC’s usage to a Hub';
  const example = preview && !host && !(remote && send && !draft.sameHub) && (!send || collect);
  const diagramKey = [remote, host, send, collect, draft.sameHub, preview].join('-');
  const header = <>
    <span>{example ? 'Preview · Example tokens' : preview ? 'Preview · Not saved' :
      data?.readOK === false && data.todayTokens != null ? 'Today · Last known usage' : 'Today · Tokens'}</span>
    <span className={styles.hint}>Scroll to zoom · Drag to pan</span>
    <ReplayFlow map={map} />
  </>;
  return <section className={styles.flow} aria-label="Usage flow">
    <div className={styles.controls}>
      <div>
        <h3>Usage source</h3>
        <div className={styles.options} role="group" aria-label="Data source">
          <button type="button" aria-pressed={!remote} onClick={() => draft.setSource('Local')}>
            <Icon name={host ? 'hub' : 'pc'} />{localLabel}
          </button>
          <button type="button" aria-pressed={remote} onClick={() => draft.setSource('Hub')}>
            <Icon name="devices" />{host ? 'Remote Hub' : 'All devices'}
          </button>
        </div>
      </div>
      <label className={styles.forward}>
        <Icon name="send" />
        <span>{sending}</span>
        <SwitchButton role="switch" label={sending} checked={send ? 'true' : 'false'}
          disabled={draft.saving} onClick={() => draft.setUpstreamEnabled(!send)} />
      </label>
    </div>
    <div ref={map} className={styles.map}>
      <NetworkMap key={diagramKey} graph={connectionGraph(draft, data, example)}
        preview={preview} header={header} onEdit={onEdit} />
      <div className={styles.caption} aria-live="polite">{flowDescription(draft)}</div>
    </div>
    <div className={styles.results} role="status">
      {preview ? <span>Preview only. Save to apply these changes.</span>
        : query.isError ? <span className={styles.error}>Connection status unavailable</span>
        : <>
          <Status ok={data?.readOK} success={remote ? 'Receiving from Hub' : host ? 'Showing Hub data' : 'Reading this PC'}
            failure={remote || host ? 'Hub read failed' : 'Local read failed'} pending={remote ? 'Connecting to Hub' : host ? 'Waiting for devices' : 'Reading usage'} />
          {host && <Status ok={data?.listenOK} success="Listening" failure="Cannot start Hub" pending="Starting Hub" />}
          {(send || host) && collect && <Status ok={data?.collectOK} success="Collected" failure="Collection failed" pending="Collecting" />}
          {send && <Status ok={data?.sendOK} success="Last send succeeded" failure="Send failed" pending="Waiting to send" />}
        </>}
    </div>
  </section>;
}
