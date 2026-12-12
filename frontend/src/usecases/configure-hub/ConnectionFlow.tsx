import { useRef } from 'react';
import { useQuery } from '@tanstack/react-query';
import type { Connection } from '@bindings/token-monitor-turzx/internal/usage/models';
import { getConnection } from '../../features/analytics/queries';
import { formatTokens } from '../../features/analytics/metrics';
import { SwitchButton } from '../../shared/SwitchButton';
import type { Draft } from './SettingsDraft';
import styles from './ConnectionFlow.module.css';

const paths = {
  pc: 'M4 4h16v13H4zM2 20h20M8 13v-2m4 2V8m4 5v-3',
  devices: 'M3 16V4h15v3M3 16h8M1 19h10M14 10h8v10h-8zM17 17h2',
  hub: 'M3 3h18v7H3zM3 14h18v7H3zM7 6.5h.2M7 17.5h.2M12 6.5h5m-5 11h5',
  screen: 'M2 4h20v15H2zM6 14a6 6 0 0 1 12 0m-6 0 3-3M9 21h6',
  edit: 'M15 5l4 4m-16 12 5-1L21 7l-4-4L4 16z',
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

type Point = [number, number];
type Edit = (target: 'pc' | 'read' | 'send' | 'server') => void;
type Result = boolean | null | undefined;

function Wire({ from, to, result, delay = false }: {
  from: Point; to: Point; result: Result; delay?: boolean;
}) {
  // All endpoints are percentages of the same canvas, so resizing needs no layout reads.
  const [x, y] = from;
  const [end, row] = to;
  const target = row === 50 ? row + (y - row) * .32 : row;
  const curve = `M0 ${y} C50 ${y} 50 ${target} 100 ${target}`;
  return <div className={styles.wire} aria-hidden data-state={result === false ? 'error' : result ? 'ok' : 'pending'}
    style={{ left: x + 12 + '%', width: end - x - 24 + '%' }}>
    <svg viewBox="0 0 100 100" preserveAspectRatio="none">
      <path d={curve} vectorEffect="non-scaling-stroke" />
      {result !== false && <path className={styles.pulse} d={curve} pathLength="1" vectorEffect="non-scaling-stroke"
        style={{ animationDelay: delay ? '760ms' : '40ms' }} />}
    </svg>
    <i style={{ top: target + '%' }} />
    {result === false && <span className={styles.fault} style={{ top: (y + target) / 2 + '%' }}>!</span>}
  </div>;
}

function Tile({ at, type, title, subtitle, value, onClick, action, muted, fraction }: {
  at: Point; type: 'pc' | 'devices' | 'hub' | 'screen'; title: string; subtitle?: string;
  value?: number | null; onClick?: () => void; action?: string; muted?: boolean; fraction?: number;
}) {
  const content = <>
    <Icon name={type} size={30} />
    <b>{title}</b>
    {subtitle && <small title={subtitle}>{subtitle}</small>}
    {value != null && <strong title={value.toLocaleString('en-US') + ' tokens'}>{formatTokens(value)}</strong>}
    {type === 'screen' && value != null && <span className={styles.unit}>tokens</span>}
    {fraction != null && value != null && value > 0 && <span className={styles.meter} aria-hidden>
      <span style={{ width: 100 * fraction + '%' }} />
    </span>}
    {onClick && <span className={styles.edit}><Icon name="edit" size={13} /></span>}
  </>;
  const props = {
    className: styles.tile, 'data-kind': type, 'data-muted': muted, 'data-compact': at[1] !== 50,
    style: { left: at[0] + '%', top: at[1] + '%' },
  };
  return onClick ? <button type="button" {...props} title={action} aria-label={action}
    aria-description={[title, subtitle, value == null ? '' : value + ' tokens'].filter(Boolean).join(', ')}
    onClick={onClick}>{content}</button>
    : <div {...props}>{content}</div>;
}

function Status({ ok, success, failure, pending }: { ok: Result; success: string; failure: string; pending: string }) {
  const state = ok == null ? 'wait' : ok ? 'ok' : 'error';
  return <span className={styles.status} data-state={state}>
    <Icon name={state} size={15} />{ok == null ? pending : ok ? success : failure}
  </span>;
}

function Diagram({ draft, data, example, onEdit }: { draft: Draft; data?: Connection; example: boolean; onEdit: Edit }) {
  const { hubEnabled: host, collectorEnabled: collect, upstreamEnabled: send, sameHub } = draft;
  const remote = draft.source === 'Hub';
  const builtIn = host && !remote;
  const split = remote && send && !sameHub;
  const direct = !host && !remote;
  const storedOnly = send && !collect && !host;
  // A stopped collector can still have today's usage in the built-in store.
  const includePC = builtIn || (sameHub && send && collect && !host);
  const relay = host && sameHub && send;
  const devices = data?.devices ?? [];
  const mine = devices.find(n => n.nodeId === (direct ? 'local' : draft.nodeId));
  const viaThisHub = relay ? devices.filter(n => n.via?.includes(draft.hubId)) : [];
  const others = devices.filter(n => (!includePC || n !== mine) && !(relay && n.via?.includes(draft.hubId)));
  // The sample amounts illustrate a draft, never a failed or empty read.
  const total = example ? direct ? 120 : includePC ? 200 : 80 : data?.todayTokens;
  const local = direct ? total : viaThisHub.length ? viaThisHub.reduce((sum, node) => sum + node.todayTokens, 0)
    : includePC ? example ? 120 : mine?.todayTokens : undefined;
  const rest = total == null ? undefined : total - (local ?? 0);
  const pcName = draft.nodeName || (direct && mine?.nodeName) || draft.nodeId;
  const otherName = others.map(n => n.nodeName || n.nodeId).join(' · ') || (data?.readOK ? 'No devices' : undefined);
  const groupName = includePC || relay ? 'Other devices' : 'Hub devices';
  const read = data?.readOK;
  const forward = data?.sendOK;
  const collecting = data?.collectOK;
  // A broken display stream tells us nothing about other devices' uploads.
  const otherResult = builtIn && data?.listenOK === false ? false :
    read && others.some(node => node.status === 'online') ? true : null;
  const pc: Point = direct ? [18, storedOnly ? 25 : 50] : [12, 25];
  const stored: Point = [18, 75];
  const other: Point = [12, 75];
  const hub: Point = [50, split ? 75 : 50];
  const target: Point = direct ? [82, 75] : split ? [50, 25] : [88, 75];
  const screen: Point = [direct ? 82 : 88, send && !remote ? 25 : 50];
  const ownServer = host && remote;
  const sendTitle = forward == null ? 'Send only' : forward ? 'Sent' : 'Send failed';
  const hostName = draft.hubId || 'Built-in Hub';
  const pcTitle = ownServer ? 'Built-in Hub' : storedOnly && remote ? 'Stored usage' : 'This PC';
  const topActive = direct || ownServer || (remote && send) || (builtIn && collect);
  const outputShare = total && local != null ? local / total : 0;
  return <div className={styles.canvas} data-preview={draft.connectionDirty}>
    {direct ? <>
      <Wire from={pc} to={screen} result={read} />
      {storedOnly && <Tile at={stored} type="devices" title="Stored usage" />}
      {send && <Wire from={storedOnly ? stored : pc} to={target} result={collecting === false ? false : forward} />}
    </> : <>
      {remote && send && <Wire from={pc} to={split ? target : hub} result={collect && collecting === false ? false : forward} />}
      {builtIn && collect && <Wire from={pc} to={hub} result={collecting} />}
      <Wire from={other} to={hub} result={otherResult} />
      <Wire from={hub} to={screen} result={read} delay />
      {builtIn && send && <Wire from={hub} to={target} result={forward} delay />}
    </>}
    <Tile at={pc} type={ownServer ? 'hub' : 'pc'} title={pcTitle} muted={!topActive}
      subtitle={topActive ? ownServer ? hostName : pcName : builtIn ? 'Not collecting' : 'Not sending'} value={local}
      action={ownServer ? 'Edit built-in Hub' : 'Edit this PC'} onClick={() => onEdit(ownServer ? 'server' : 'pc')} />
    {!direct && <>
      <Tile at={other} type="devices" title={others.length > 1 ? groupName + ' (' + others.length + ')' : groupName}
        subtitle={otherName} value={rest} />
      <Tile at={hub} type="hub" title={builtIn ? 'Built-in Hub' : split ? 'Display Hub' : 'Hub'}
        subtitle={builtIn ? hostName : data?.hubId} value={total}
        action={builtIn ? 'Edit built-in Hub' : 'Edit Hub connection'} onClick={() => onEdit(builtIn ? 'server' : 'read')} />
    </>}
    {send && (!remote || split) && <Tile at={target} type="hub" title="Upstream Hub" subtitle={sendTitle}
      action="Edit send destination" onClick={() => onEdit('send')} />}
    <Tile at={screen} type="screen" title="On screen" value={total}
      subtitle={total == null ? remote ? 'Hub total' : builtIn ? 'Built-in Hub' : 'This PC' : undefined}
      fraction={outputShare} />
  </div>;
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

export function ConnectionFlow({ draft, onEdit }: { draft: Draft; onEdit: Edit }) {
  const { connectionDirty: preview, hubEnabled: host, upstreamEnabled: send, collectorEnabled: collect } = draft;
  const query = useQuery({ ...getConnection(draft.saved.generation), enabled: !preview });
  const data = !preview && !query.isError && query.data?.source === draft.source ? query.data : undefined;
  const map = useRef<HTMLDivElement>(null);
  function replay() {
    // Reduced motion pauses automatic travel. Explicit playback is still available.
    for (const animation of map.current?.getAnimations({ subtree: true }) ?? []) {
      if (!(animation instanceof CSSAnimation)) continue;
      animation.currentTime = 0;
      animation.play();
    }
  }
  const remote = draft.source === 'Hub';
  const localLabel = host ? 'Built-in Hub' : 'This PC only';
  const sending = host ? 'Forward to an upstream Hub' : send && !collect ? 'Forward stored usage' : 'Send this PC’s usage to a Hub';
  const example = preview && !host && !(remote && send && !draft.sameHub) && (!send || collect);
  const diagramKey = [remote, host, send, collect, draft.sameHub, preview, data?.readOK, data?.sendOK].join('-');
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
      <div className={styles.mapHeader}>
        <span>{example ? 'Preview · Example tokens' : preview ? 'Preview · Not saved' :
          data?.readOK === false && data.todayTokens != null ? 'Today · Last known usage' : 'Today · Tokens'}</span>
        <button type="button" className={styles.replay} onClick={replay}><Icon name="replay" size={16} />Replay flow</button>
      </div>
      <Diagram key={diagramKey} data={data} draft={draft} example={example} onEdit={onEdit} />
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
