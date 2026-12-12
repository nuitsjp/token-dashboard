import type { Details } from '@bindings/token-monitor-turzx/internal/usage/models';
import { useMemo, useState } from 'react';
import { Select, Tooltip } from '@mantine/core';
import { dailySeries, formatCost, formatTokens, localDate, offsetDay, type Day, type Metric } from '../../features/analytics/metrics';
import styles from './Dashboard.module.css';

const periods = [7, 30, 90];
const dayLabel = (day: Day) => day.date + (day.recorded
  ? ` · ${formatTokens(day.tokens)} tokens · ${formatCost(day.costUsd)}`
  : ' · No usage reported');
const shortDate = (key: string) => new Date(key).toLocaleDateString('en-US', { month: 'short', day: 'numeric', timeZone: 'UTC' });
const valueLabel = (metric: Metric, value: number) => metric === 'costUsd' ? formatCost(value) : formatTokens(value);

function Trend({ series, metric }: { series: Day[]; metric: Metric }) {
  const max = Math.max(...series.map(day => day[metric]));
  const [focus, setFocus] = useState('');
  const selected = series.find(day => day.date === focus);
  const total = series.reduce((sum, day) => sum + day[metric], 0);
  return <>
    <div className={styles.chartReadout} aria-live="polite">
      <strong>{valueLabel(metric, selected ? selected[metric] : total)}</strong>
      <span>{selected ? selected.date + (selected.recorded ? '' : ' · No usage reported') :
        (metric === 'tokens' ? 'tokens' : 'estimated cost') + ' in ' + series.length + ' days'}</span>
    </div>
    <div className={styles.chart} role="group" aria-label="Daily trend"
      onPointerLeave={() => setFocus('')} onBlur={() => setFocus('')}>
      <div className={styles.ticks}>
        <span>{valueLabel(metric, max)}</span>
        <span>{max > 0 ? valueLabel(metric, max / 2) : ''}</span>
        <span>0</span>
      </div>
      <div className={styles.bars} data-metric={metric}>
        {series.map((day, i) =>
          <div key={day.date} role="img" aria-label={dayLabel(day)}
            tabIndex={day.date === (selected?.date ?? series.at(-1)?.date) ? 0 : -1}
            onPointerEnter={() => setFocus(day.date)} onFocus={() => setFocus(day.date)}
            onKeyDown={event => {
              if (event.key !== 'ArrowRight' && event.key !== 'ArrowLeft') return;
              event.preventDefault();
              const target = event.key === 'ArrowRight' ? event.currentTarget.nextElementSibling : event.currentTarget.previousElementSibling;
              if (target instanceof HTMLElement) target.focus();
            }}>
            <span style={{ height: (max ? day[metric] * 100 / max : 0) + '%' }}
              data-empty={!day[metric]} data-current={i === series.length - 1} />
          </div>)}
      </div>
    </div>
    <div className={styles.axis}>
      {[0, 1, 2, 3].map(tick => <span key={tick}>{shortDate(series[Math.round(tick * (series.length - 1) / 3)].date)}</span>)}
    </div>
  </>;
}

function Calendar({ details, tool, metric, today }: { details: Details; tool: string; metric: Metric; today: string }) {
  const [offset, setOffset] = useState(0);
  const end = offset ? offsetDay(today, -offset * 364 + (6 - new Date(today).getUTCDay())) : today;
  const length = 364 - (6 - new Date(end).getUTCDay());
  const series = useMemo(() => dailySeries(details.daily ?? [], tool, end, length), [details, tool, end, length]);
  const recorded = new Set(details.daily?.map(day => day.date));
  const max = Math.max(...series.map(day => day[metric]));
  const canGoBack = (details.daily?.[0]?.date ?? today) < series[0].date;
  return <section className={styles.calendar} aria-label="Activity heatmap">
    <div className={styles.calendarHead}>
      <span>Activity history · {series[0].date} – {end}</span>
      <div className={styles.legend} aria-hidden>
        Less {[0, 1, 2, 3, 4].map(value => <i key={value} data-level={value} />)} More
      </div>
      {(canGoBack || offset > 0) && <div className={styles.segment}>
        <button disabled={!canGoBack} onClick={() => setOffset(offset + 1)}>Earlier</button>
        <button disabled={!offset} onClick={() => setOffset(offset - 1)}>Later</button>
      </div>}
    </div>
    <div className={styles.calendarBody}>
      <div className={styles.weekdays} aria-hidden><span>Mon</span><span>Wed</span><span>Fri</span></div>
      <div className={styles.cells} role="list" aria-label="Daily activity cells">
        {series.map(day => !recorded.has(day.date)
          ? <i key={day.date} aria-hidden />
          : <Tooltip key={day.date} label={dayLabel(day)} openDelay={50}>
              <i role="listitem" aria-label={dayLabel(day)} data-date={day.date}
                data-level={max ? Math.ceil(day[metric] * 4 / max) : 0} />
            </Tooltip>)}
      </div>
    </div>
  </section>;
}

export function Activity({ details }: { details: Details }) {
  const [metric, setMetric] = useState<Metric>('tokens');
  const [days, setDays] = useState(30);
  const [filter, setFilter] = useState('');
  const tools = (details.clients ?? []).map(c => c.client);
  const tool = tools.includes(filter) ? filter : '';
  const today = localDate(new Date());
  const series = useMemo(() => dailySeries(details.daily ?? [], tool, today, days), [details, tool, today, days]);
  return <section className={styles.panel} aria-label="Activity">
    <div className={styles.panelHead}>
      <h3>Daily usage</h3>
      <div className={styles.controls}>
        <Select aria-label="Filter by tool" size="xs" w={134} data={[{ value: '', label: 'All tools' }, ...tools]}
          value={tool} allowDeselect={false} onChange={value => setFilter(value ?? '')} />
        <div className={styles.segment} role="group" aria-label="Metric">
          <button aria-pressed={metric === 'tokens'} onClick={() => setMetric('tokens')}>Tokens</button>
          <button aria-pressed={metric === 'costUsd'} onClick={() => setMetric('costUsd')}>Cost</button>
        </div>
        <div className={styles.segment} role="group" aria-label="Trend period">
          {periods.map(n => <button key={n} aria-pressed={days === n} onClick={() => setDays(n)}>{n}d</button>)}
        </div>
      </div>
    </div>
    {details.daily?.length ? <>
      <Trend series={series} metric={metric} />
      <Calendar details={details} tool={tool} metric={metric} today={today} />
    </> : <p className={styles.empty}>No daily history recorded yet.</p>}
  </section>;
}
