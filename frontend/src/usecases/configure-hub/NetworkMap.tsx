import { useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { formatTokens } from '../../features/analytics/metrics';
import { cardHeight, cardWidth, type EditTarget, type GraphNode, type connectionGraph } from './connectionGraph';
import styles from './ConnectionFlow.module.css';

const actions = { pc: 'Edit this PC', server: 'Edit built-in Hub', read: 'Edit Hub connection', send: 'Edit send destination' };
type Edit = (target: EditTarget) => void;

function Card({ item, onEdit }: { item: GraphNode; onEdit: Edit }) {
  const { title, detail, status, tokens, edit, kind } = item;
  const label = [title, detail, status, tokens == null ? '' : tokens.toLocaleString('en-US') + ' tokens'].filter(Boolean).join(' · ');
  const props = {
    className: styles.node, 'data-kind': kind, 'data-status': status,
    style: { left: item.x, top: item.y, width: cardWidth, height: cardHeight },
    title: label,
  };
  const content = <>
    <b>{title}</b>
    {detail && <small>{detail}</small>}
    {edit && <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" aria-hidden>
      <path d="M15 5l4 4m-16 12 5-1L21 7l-4-4L4 16z" />
    </svg>}
    <span>
      {tokens != null && <strong>{formatTokens(tokens)}</strong>}
      {status && <small>{status}</small>}
    </span>
  </>;
  return edit ? <button type="button" {...props} aria-label={actions[edit]} aria-description={label}
    onClick={() => onEdit(edit)}>{content}</button> : <div {...props}>{content}</div>;
}

type View = { x: number; y: number; scale: number };
function zoom(view: View, factor: number, x: number, y: number, min: number) {
  const scale = Math.min(3, Math.max(min, view.scale * factor));
  return { scale, x: x - (x - view.x) * scale / view.scale, y: y - (y - view.y) * scale / view.scale };
}

export function NetworkMap({ graph, onEdit, header, preview }: {
  graph: ReturnType<typeof connectionGraph>; onEdit: Edit; header: ReactNode; preview: boolean;
}) {
  const viewport = useRef<HTMLDivElement>(null);
  const drag = useRef<{ id: number; x: number; y: number } | null>(null);
  const [size, setSize] = useState({ width: 0, height: 0 });
  const [manual, setManual] = useState<View | null>(null);
  useLayoutEffect(() => {
    const el = viewport.current!;
    const observer = new ResizeObserver(([entry]) => setSize(entry.contentRect));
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
          {graph.edges.map(({ from, to, result }) => {
            const x = from.x + cardWidth + 3;
            const end = to.x - 10;
            const mid = (x + end) / 2;
            const y = from.y + cardHeight / 2;
            const bottom = to.y + cardHeight / 2;
            const path = `M${x} ${y} C${mid} ${y} ${mid} ${bottom} ${end} ${bottom}`;
            return <g key={from.id + ':' + to.id} className={styles.wire} data-state={result == null ? 'pending' : result ? 'ok' : 'error'}>
              <path d={path} />
              <polygon fill="currentColor" points={`${end},${bottom-4} ${end+7},${bottom} ${end},${bottom+4}`} />
              {(result || (preview && result == null)) && <path className={styles.pulse} d={path} pathLength="1"
                style={{ animationDelay: from.x / 300 + 's' }} />}
              {result === false && <text x={mid} y={(y + bottom) / 2 - 5} fill="currentColor" textAnchor="middle">!</text>}
            </g>;
          })}
        </svg>
        {graph.nodes.map(item => <Card key={item.id} item={item} onEdit={onEdit} />)}
      </div>
    </div>
  </>;
}
