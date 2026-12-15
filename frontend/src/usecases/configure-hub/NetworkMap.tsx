import { useId, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { formatTokens } from '../../features/analytics/metrics';
import { SwitchButton } from '../../shared/SwitchButton';
import { cardHeight, cardWidth, type Edge, type EditTarget, type Role, type GraphNode, type connectionGraph } from './connectionGraph';
import styles from './ConnectionFlow.module.css';

const actions = { pc: 'Edit this PC', server: 'Edit built-in Hub', read: 'Edit Hub connection', send: 'Edit send destination' };
type Edit = (target: EditTarget) => void;

const icons = {
  Hub: 'M9 2h6v6H9zM2 16h6v6H2zM16 16h6v6h-6zM12 8v4M5 16v-4h14v4',
  Collector: 'M3 12h4l3-8 4 16 3-8h4',
  Display: 'M2 4h20v13H2zM8 21h8m-4-4v4',
  server: 'M3 3h18v7H3zM3 14h18v7H3zM6 7h1m0 10h1M14 7h4m-4 10h4',
  pc: 'M3 3h18v13H3zM8 21h8m-4-5v5',
  edit: 'M15 5l4 4m-16 12 5-1L21 7l-4-4L4 16z',
};

function Icon({ name, size = 15 }: { name: keyof typeof icons; size?: number }) {
  return <svg aria-hidden width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor"
    strokeLinecap="round" strokeLinejoin="round" strokeWidth="1.8"><path d={icons[name]} /></svg>;
}

const roles: Role[] = ['Hub', 'Collector', 'Display'];
type HubSelection = { selected?: string; onHub?: (id: string) => void };
function Card({ item, onEdit, selected, onHub }: { item: GraphNode; onEdit: Edit } & HubSelection) {
  const { title, status, edit, local } = item;
  const hub = item.roles.Hub !== undefined;
  const relay = !edit && hub && onHub;
  const active = roles.filter(role => item.roles[role] !== undefined);
  const detail = [status, local && title !== 'This PC' && 'This PC'].filter(Boolean).join(' · ');
  const label = [title, detail, ...active.map(role => role + ' ' + (item.roles[role]?.toLocaleString('en-US') ?? '—'))]
    .filter(Boolean).join(' · ');
  const props = {
    'data-selected': selected === item.id || undefined,
    className: styles.node, 'data-kind': local ? 'pc' : hub ? 'hub' : 'device', 'data-status': status,
    style: { left: item.x, top: item.y, width: cardWidth, height: cardHeight(item) },
    title: label,
  };
  const identity = <>
    <Icon name={hub ? 'server' : 'pc'} size={34} />
    <span><b>{title}</b>{detail && <small>{detail}</small>}</span>
    {(edit || relay) && <Icon name="edit" size={13} />}
  </>;
  const content = <>
    {edit === 'server' || item.uploadControl ? <button type="button" className={styles.identity} aria-label={actions.pc}
      onClick={() => onEdit('pc')}>{identity}</button> : <span className={styles.identity}>{identity}</span>}
    {active.map(role => {
      const value = item.roles[role];
      const fields = <>
        <span><Icon name={role} />{role}{role === 'Hub' && edit === 'server' && <Icon name="edit" size={12} />}</span>
        <strong>{value == null ? '—' : formatTokens(value)}</strong>
      </>;
      return role === 'Hub' && edit === 'server'
        ? <button key={role} type="button" className={styles.role} data-role={role} aria-label={actions.server}
          onClick={() => onEdit('server')}>{fields}</button>
        : <span key={role} className={styles.role} data-role={role}>{fields}</span>;
    })}
    {item.uploadControl && <label className={styles.upload}>
      Usage upload
      <SwitchButton role="switch" label="Usage upload" checked={item.uploadControl.enabled ? 'true' : 'false'}
        onClick={item.uploadControl.toggle} />
    </label>}
  </>;
  if (relay) return <button type="button" {...props} aria-label={'Manage tokens for ' + title}
    aria-description={label} onClick={() => relay(item.id)}>{content}</button>;
  return edit && edit !== 'server' && !item.uploadControl ? <button type="button" {...props} aria-label={actions[edit]} aria-description={label}
    onClick={() => onEdit(edit)}>{content}</button> : <div {...props}>{content}</div>;
}

function Arrow({ id, color }: { id: string; color: string }) {
  return <marker id={id} markerUnits="userSpaceOnUse" markerWidth="15" markerHeight="15" refX="3" refY="7.5" orient="auto-start-reverse">
    <path d="M0 0L15 7.5 0 15 3 7.5Z" fill={color} />
  </marker>;
}

// The two hard stops on each side leave a transparent diagonal cut, without blending the colors.
function Cut({ id, x, y, dx, dy, start, end }: {
  id: string; x: number; y: number; dx: number; dy: number; start: string; end: string;
}) {
  // Lengthen the diagonal on steep routes (45° to 68°), keeping the gap 2 units wide.
  const slant = Math.min(2.5, Math.max(1, Math.abs(dy) / (2 * dx)));
  const length = 10 / (Math.hypot(dx, dy) * Math.hypot(1, slant));
  const u = (dx + slant * Math.abs(dy)) * length;
  const v = (dy + slant * (dy > 0 ? -dx : dx)) * length;
  return <linearGradient id={id} gradientUnits="userSpaceOnUse" x1={x-u} x2={x+u} y1={y-v} y2={y+v}>
    <stop offset=".45" stopColor={start} /><stop offset=".45" stopOpacity="0" />
    <stop offset=".55" stopOpacity="0" /><stop offset=".55" stopColor={end} />
  </linearGradient>;
}

const mint = 'var(--mint)';
const violet = 'var(--lilac)';
const error = 'var(--rose)';
function Wire({ edge, preview, prefix }: { edge: Edge; preview: boolean; prefix: string }) {
  const id = useId();
  const { child, parent, upload, stream, offset } = edge;
  const forward = child.x < parent.x;
  const up = upload === undefined ? undefined : upload === false ? 'error' : 'upload';
  const down = stream === undefined ? undefined : stream === false ? 'error' : 'stream';
  const start = forward ? down : up;
  const finish = forward ? up : down;
  const x = (forward ? child.x : parent.x) + cardWidth + (start ? 17 : 5);
  const end = (forward ? parent.x : child.x) - (finish ? 17 : 5);
  const mid = (x + end) / 2;
  const cy = child.y + cardHeight(child) / 2;
  const py = parent.y + cardHeight(parent) / 2 + offset;
  const [y, bottom] = forward ? [cy, py] : [py, cy];
  let path = `M${x} ${y} C${mid} ${y} ${mid} ${bottom} ${end} ${bottom}`;
  if (child.uploadControl && down && !up && child.x - parent.x > 2 * cardWidth) {
    const from = parent.x + cardWidth - 24;
    const to = child.x + cardWidth / 2;
    const fromY = parent.y + cardHeight(parent) + 5;
    const toY = child.y + cardHeight(child) + 17;
    const lane = Math.max(fromY + 14, toY + 12);
    path = `M${from} ${fromY} Q${from} ${lane} ${from + 16} ${lane} H${to - 32} Q${to} ${lane} ${to} ${toY}`;
  }
  const colors = { upload: mint, stream: violet, error };
  const pending = !preview && (upload === null || stream === null);
  return <g className={styles.wire} opacity={pending ? .68 : 1}>
    {start && finish && <Cut id={id} x={mid} y={(y+bottom)/2} dx={end-x} dy={2*(bottom-y)}
      start={colors[start]} end={colors[finish]} />}
    <path d={path} fill="none" strokeWidth="4.25" strokeLinecap="round" strokeDasharray={pending ? '5 7' : undefined}
      markerStart={start && `url(#${prefix}-${start})`} markerEnd={finish && `url(#${prefix}-${finish})`}
      stroke={start && finish ? `url(#${id})` : colors[(start ?? finish)!]} />
    {[stream, upload].map((result, index) => (result || (preview && result === null)) &&
      <path key={index} className={styles.pulse} d={path} pathLength="1"
        style={{ animationDirection: (index === 1) === forward ? 'normal' : 'reverse',
          animationDelay: index === 1 ? '40ms' : '840ms' }} />)}
  </g>;
}

function Legend({ prefix }: { prefix: string }) {
  return <div className={styles.legend}>
    {['Usage upload', 'Display stream', 'Upload & stream', 'Offline route'].map((text, i) =>
      <span key={text}><svg width="48" height="16" aria-hidden>
        {i === 2 && <Cut id={prefix + '-both'} x={24} y={8} dx={1} dy={0} start={violet} end={mint} />}
        <path d={i === 2 ? 'M13 8H35' : i === 3 ? 'M4 8H44' : 'M4 8H35'} strokeWidth={3.5} strokeLinecap="round"
          stroke={[mint, violet, `url(#${prefix}-both)`, '#a6b0c1'][i]} strokeDasharray={i === 3 ? '4 6' : undefined}
          markerStart={i === 2 ? `url(#${prefix}-stream)` : undefined}
          markerEnd={i === 3 ? undefined : `url(#${prefix}-${i === 1 ? 'stream' : 'upload'})`} />
      </svg>{text}</span>)}
  </div>;
}

type View = { x: number; y: number; scale: number };
function zoom(view: View, factor: number, x: number, y: number, min: number) {
  const scale = Math.min(3, Math.max(min, view.scale * factor));
  return { scale, x: x - (x - view.x) * scale / view.scale, y: y - (y - view.y) * scale / view.scale };
}

export function NetworkMap({ graph, onEdit, header, preview, selected, onHub }: {
  graph: ReturnType<typeof connectionGraph>; onEdit: Edit; header: ReactNode; preview: boolean;
} & HubSelection) {
  const prefix = useId();
  const viewport = useRef<HTMLDivElement>(null);
  const drag = useRef<{ id: number; x: number; y: number } | null>(null);
  const [size, setSize] = useState({ width: 0, height: 0 });
  const [manual, setManual] = useState<View | null>(null);
  useLayoutEffect(() => {
    const el = viewport.current!;
    const observer = new ResizeObserver(([entry]) => {
      setSize(entry.contentRect);
      setManual(null);
    });
    observer.observe(el);
    return () => observer.disconnect();
  }, []);
  const fit = size.width > 24 && size.height > 24 ?
    Math.min(1.2, (size.width - 24) / graph.width, (size.height - 24) / graph.height) : 1;
  const min = Math.min(.25, fit);
  const view = useMemo(() => manual ?? {
    x: (size.width - graph.width * fit) / 2, y: (size.height - graph.height * fit) / 2, scale: fit,
  }, [manual, size, graph.width, graph.height, fit]);
  useLayoutEffect(() => {
    const el = viewport.current!;
    function wheel(event: WheelEvent) {
      event.preventDefault();
      const rect = el.getBoundingClientRect();
      const delta = event.deltaMode === 0 ? event.deltaY : event.deltaY * 18;
      const factor = Math.exp(-Math.max(-240, Math.min(delta, 240)) / 600);
      setManual(current => zoom(current ?? view, factor, event.clientX - rect.left, event.clientY - rect.top, min));
    }
    el.addEventListener('wheel', wheel, { passive: false });
    return () => el.removeEventListener('wheel', wheel);
  }, [view, min]);
  function change(factor: number) {
    setManual(zoom(view, factor, size.width / 2, size.height / 2, min));
  }
  return <>
    <div className={styles.mapHeader}>
      {header}
      <div className={styles.zoom} role="group" aria-label="Network zoom">
        <button type="button" aria-label="Zoom out" disabled={view.scale <= min} onClick={() => change(.8)}>−</button>
        <span>{Math.round(view.scale * 100)}%</span>
        <button type="button" aria-label="Zoom in" disabled={view.scale >= 3} onClick={() => change(1.25)}>+</button>
        <button type="button" onClick={() => setManual(null)}>Fit</button>
      </div>
    </div>
    <div ref={viewport} className={styles.viewport} role="group" aria-label="Device network"
      onPointerDown={event => {
        if (event.button !== 0 || (event.target as HTMLElement).closest('[data-kind]')) return;
        event.currentTarget.setPointerCapture(event.pointerId);
        drag.current = { id: event.pointerId, x: event.clientX - view.x, y: event.clientY - view.y };
      }}
      onPointerMove={event => {
        const start = drag.current;
        if (start?.id === event.pointerId) setManual({ scale: view.scale, x: event.clientX - start.x, y: event.clientY - start.y });
      }}
      onLostPointerCapture={() => { drag.current = null; }}>
      <div className={styles.graph} data-preview={preview} style={{
        width: graph.width, height: graph.height, transform: 'translate(' + view.x + 'px,' + view.y + 'px) scale(' + view.scale + ')',
      }}>
        <svg width={graph.width} height={graph.height} aria-hidden>
          <defs>
            <Arrow id={prefix + '-upload'} color={mint} />
            <Arrow id={prefix + '-stream'} color={violet} />
            <Arrow id={prefix + '-error'} color={error} />
          </defs>
          {graph.edges.map(edge => <Wire key={edge.child.id + ':' + edge.parent.id}
            edge={edge} prefix={prefix} preview={preview} />)}
        </svg>
        {graph.nodes.map(item => <Card key={item.id} item={item} onEdit={onEdit} selected={selected} onHub={onHub} />)}
      </div>
    </div>
    {graph.edges.length > 0 && <Legend prefix={prefix} />}
  </>;
}
