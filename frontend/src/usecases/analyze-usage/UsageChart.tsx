import { useCallback, useEffect, useMemo, useState, type KeyboardEvent } from 'react';
import { GRAY, type Colors } from './brands';
import { Named } from './Named';
import { amount, axis, mega, money, OTHER, type Bar, type Dim, type Metric, type Range, type UsageBar } from './usage';
import styles from './Dashboard.module.css';

const HEIGHT = 170;

type Props = {
  bars: UsageBar[]; dim: Dim; metric: Metric; colors: Colors; days: Range | null;
  names: (dim: Dim, name: string) => string;
  onPick: (first: Bar, last: Bar) => void;
};

export function UsageChart({ bars, dim, metric, colors, days, names, onPick }: Props) {
  const [shown, setShown] = useState<number | null>(null);
  const [drag, setDrag] = useState<number | null>(null);
  useEffect(() => {
    if (drag === null) return;
    const cancel = () => setDrag(null);
    window.addEventListener('pointerup', cancel);
    window.addEventListener('pointercancel', cancel);
    return () => { window.removeEventListener('pointerup', cancel); window.removeEventListener('pointercancel', cancel); };
  }, [drag]);

  const columns = useMemo(() => bars.map(bar => {
    const { groups, total } = bar;
    const parts = [...colors].flatMap(([name, color]) => groups.has(name) ? [{ name, color, value: groups.get(name)![metric] }] : []);
    const other = total[metric] - parts.reduce((left, part) => left + part.value, 0);
    if (other > total[metric] * 1e-6) parts.push({ name: OTHER, color: GRAY, value: other });
    return { bar, total, parts };
  }), [bars, metric, colors]);
  const steps = axis(columns.reduce((largest, column) => Math.max(largest, column.total[metric]), 0));
  const max = steps.at(-1) || 1;
  const average = columns.reduce((total, column) => total + column.total[metric], 0) / columns.length;
  const picked = useCallback((bar: Bar) => !!days && bar.range[0] >= days[0] && bar.range[1] <= days[1], [days]);
  const labelEvery = Math.max(1, Math.ceil(columns.length / (bars[0].month ? 8 : 6)));
  const tip = shown === null ? undefined : columns[shown];

  function move(event: KeyboardEvent<HTMLElement>) {
    const target = event.key === 'ArrowRight' ? event.currentTarget.nextElementSibling : event.key === 'ArrowLeft' ? event.currentTarget.previousElementSibling : null;
    if (!(target instanceof HTMLButtonElement)) return;
    event.preventDefault();
    target.focus();
  }

  // Hover only moves the tooltip. While dragging, also update the highlighted range.
  const preview = drag === null ? null : shown;
  const buttons = useMemo(() => {
    const focusable = columns.findIndex(column => picked(column.bar));
    return columns.map(({ bar, total, parts }, i) => {
      const on = drag !== null && preview !== null ? i >= Math.min(drag, preview) && i <= Math.max(drag, preview) : picked(bar);
      const values = [mega(total.tokens) + ' tokens', money(total.cost)];
      return <button key={bar.range[0]} className={styles.col} data-on={on} data-dim={!!days && !picked(bar)}
        aria-pressed={picked(bar)} tabIndex={i === (focusable < 0 ? columns.length - 1 : focusable) ? 0 : -1}
        aria-label={[bar.name + ': ' + values.join(', '), ...parts.map(part => names(dim, part.name) + ' ' + amount(metric, part.value))].join(', ')}
        onPointerEnter={() => setShown(i)} onPointerLeave={() => setShown(null)}
        onFocus={() => setShown(i)} onBlur={() => setShown(null)} onKeyDown={move}
        onPointerDown={event => { if (event.button === 0) setDrag(i); }}
        onPointerUp={() => { if (drag !== null) onPick(bars[drag], bar); }}
        // A click without a pointer comes from the keyboard.
        onClick={event => { if (event.detail === 0) onPick(bar, bar); }}>
        <span>{parts.map(({ color, value }, slot) => {
          const height = value / max * HEIGHT, gap = height >= 5 ? 2 : 0;
          return <i key={slot} style={{ height: height - gap, marginTop: gap, background: color }} />;
        })}</span>
      </button>;
    });
  }, [columns, picked, drag, preview, days, names, dim, metric, onPick, bars, max]);

  return <div className={styles.chart}>
    <div className={styles.ticks} aria-hidden>
      {steps.map(value => <span key={value} style={{ bottom: value / max * 100 + '%' }}>
        {value ? amount(metric, value).replace(/\.0+(?=M|$)/, '') : '0'}</span>)}
    </div>
    <div className={styles.plot}>
      {steps.slice(1).map(value => <hr key={value} style={{ bottom: value / max * 100 + '%' }} />)}
      <div className={styles.columns} role="group" aria-label="Usage over time">
        {buttons}
      </div>
      {average > 0 && <div className={styles.average} style={{ bottom: average / max * 100 + '%' }}><span>avg {amount(metric, average)}</span></div>}
      {tip && shown !== null && <div className={styles.tip} role="tooltip" style={shown < columns.length / 2
        ? { left: `calc(${(shown + 1) / columns.length * 100}% + 8px)` } : { right: `calc(${(1 - shown / columns.length) * 100}% + 8px)` }}>
        <p>{tip.bar.name}<b>{amount(metric, tip.total[metric])}{metric === 'tokens' && ' tokens'}</b>{metric === 'tokens' ? money(tip.total.cost) : mega(tip.total.tokens) + ' tokens'}</p>
        {[...tip.parts].reverse().map(part => <div key={part.name}>
          <Named dim={dim} name={part.name} text={names(dim, part.name)} color={colors.get(part.name)} size={14} />
          <b>{amount(metric, part.value)}</b>
        </div>)}
        <em>{tip.bar.month ? 'Click to open this month' : picked(tip.bar) ? 'Click to go back to the whole period' : 'Click for this day, drag for several days'}</em>
      </div>}
    </div>
    <div className={styles.axis} aria-hidden>
      {columns.map(({ bar }, i) => (columns.length - 1 - i) % labelEvery === 0 &&
        <span key={bar.range[0]} style={{ left: (i + .5) / columns.length * 100 + '%' }}>{bar.month ? bar.name.replace(' 20', " '") : bar.name}</span>)}
    </div>
  </div>;
}
