import { memo, useMemo, useState, type KeyboardEvent } from 'react';
import { byDay, long, mega, money, short, weekday, dateOf, type Filter, type Metric, type Range, type DayRows } from './usage';
import styles from './Dashboard.module.css';

type Props = { rows: DayRows[]; filter: Filter; metric: Metric; today: number; days: Range | null; onPick: (day: number) => void };

export const Activity = memo(function Activity({ rows, filter, metric, today, days, onPick }: Props) {
  const [page, setPage] = useState(0);
  const end = page ? today - page * 364 + 6 - weekday(today) : today;
  const start = end - weekday(end) - 51 * 7;
  const used = useMemo(() => byDay(rows, filter), [rows, filter]);
  const cells = Array.from({ length: end - start + 1 }, (_, i) => start + i);
  // Quartiles keep ordinary days readable next to an extreme one.
  const sorted = cells.map(day => used.get(day)?.[metric] ?? 0).filter(Boolean).sort((a, b) => a - b);
  const cut = (part: number) => sorted[Math.floor(sorted.length * part)] ?? 0;
  const level = (value: number) => !value ? 0 : value <= cut(.25) ? 1 : value <= cut(.5) ? 2 : value <= cut(.8) ? 3 : 4;
  const canGoBack = [...used.keys()].some(day => day < start);
  const focusable = days && days[0] >= start && days[0] <= end ? days[0] : end;
  function move(event: KeyboardEvent<HTMLElement>, day: number) {
    const step = { ArrowUp: -1, ArrowDown: 1, ArrowLeft: -7, ArrowRight: 7 }[event.key];
    const target = step && event.currentTarget.parentElement?.querySelector(`[data-day="${day + step}"]`);
    if (!(target instanceof HTMLButtonElement)) return;
    event.preventDefault();
    target.focus();
  }
  return <section className={styles.panel} aria-label="Activity">
    <div className={styles.row}>
      <h3>Activity</h3>
      <span className={styles.muted}>{page ? long(start) + ' – ' + long(end) : 'Last 12 months'}. Click a day to go there.</span>
      {(canGoBack || page > 0) && <div className={styles.segment + ' ' + styles.push}>
        <button disabled={!canGoBack} onClick={() => setPage(page + 1)}>Earlier</button>
        <button disabled={!page} onClick={() => setPage(page - 1)}>Later</button>
      </div>}
    </div>
    <div className={styles.calendar}>
      <div className={styles.months} aria-hidden>
        {cells.filter(day => dateOf(day).getUTCDate() === 1).map(day => <span key={day} style={{ left: Math.floor((day - start) / 7) / 52 * 100 + '%' }}>
          {short(day).split(' ')[0]}</span>)}
      </div>
      <div className={styles.weekdays} aria-hidden><span>Mon</span><span>Wed</span><span>Fri</span></div>
      <div className={styles.cells} role="group" aria-label="Daily activity">
        {cells.map(day => {
          const entry = used.get(day);
          const text = short(day) + ' · ' + (entry ? mega(entry.tokens) + ' tokens · ' + money(entry.cost) : 'No usage recorded');
          return <button key={day} data-day={day} title={text} aria-label={text} tabIndex={day === focusable ? 0 : -1}
            data-level={entry && level(entry[metric])} data-on={!!days && day >= days[0] && day <= days[1]}
            onKeyDown={event => move(event, day)} onClick={() => onPick(day)} />;
        })}
      </div>
    </div>
  </section>;
});
