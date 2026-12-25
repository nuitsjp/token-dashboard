import type { Dashboard } from '@bindings/token-monitor-turzx/internal/analytics/models';
import { useEffect, useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Title } from '@mantine/core';
import { formatTokens, localDate } from '../../features/analytics/metrics';
import { analyticsKey, getDashboard, subscribeAnalytics } from '../../features/analytics/queries';
import { ErrorNotice } from '../../shared/ErrorNotice';
import { useSettingsDraft } from '../configure-hub/SettingsDraft';
import { Activity } from './Activity';
import { assignColors, toolName, type Colors } from './brands';
import { Icon, Named } from './Named';
import { SideList, UsageTable, type Item } from './UsageTable';
import { UsageChart } from './UsageChart';
import {
  ago, amount, barsOf, cacheHit, canSelect, change, compare, dayOf, dims, group, hubOf, initialView, long, mega, money, periods, previousOf,
  rangeOf, readHistory, shareText, short, spanText, sum, undecided, unitCost,
  type Bar, type Dim, type Entry, type Filter, type Metric, type Period, type Range, type Row, type View,
} from './usage';
import styles from './Dashboard.module.css';

const dimNames = Object.keys(dims) as Dim[];
const periodNames = Object.entries(periods) as [Period, string][];
// Kept while this window exists. A new window begins with the default again.
let saved = initialView;

function Figures({ entry, metric }: { entry: Pick<Entry, Metric>; metric: Metric }) {
  const tokens = <span title={entry.tokens.toLocaleString('en-US') + ' tokens'}>{mega(entry.tokens)}<em> tokens</em></span>, cost = money(entry.cost);
  return <><strong>{metric === 'tokens' ? tokens : cost}</strong> <b>{metric === 'tokens' ? cost : tokens}</b></>;
}

const loadingText: Record<string, string> = {
  cached: 'Showing the last snapshot · Refreshing usage…',
  today: 'Today is provisional · Reading full history and calculating costs…',
  discovering: 'Discovering AI tools…',
};

function LoadingCards({ data }: { data: Dashboard }) {
  const { today, month, allTime } = data.periods;
  const cards = [{ name: 'Today', period: today }, ...periodNames.map(([id, name]) => ({ name, period: { month, all: allTime }[id as string] }))];
  const stage = data.pending ?? '';
  return <>
    <div className={styles.cards}>
      {cards.map(({ name, period }) => <div key={name} className={styles.card}>
        <span>{name}</span>
        {period && stage === 'cached' ? <Figures metric="tokens" entry={{ tokens: period.totalTokens, cost: period.costUsd }} />
          : period && stage === 'today' && name === 'Today' ? <><strong>{mega(period.totalTokens)}<em> tokens</em></strong><i className={styles.skeleton} aria-hidden /></>
          : <><i className={styles.skeleton} aria-hidden /><i className={styles.skeleton} aria-hidden /></>}
      </div>)}
    </div>
    <p role="status" className={styles.loading}>{loadingText[stage] ?? 'Loading usage history…'}</p>
  </>;
}

export function UsageDashboard() {
  const hint = useSettingsDraft()?.displayOffHint;
  if (hint) return <div className={styles.dashboard}>
    <Title order={2}>Dashboard</Title>
    <p role="status" className={styles.empty}>Display is off on this PC. {hint}</p>
  </div>;
  return <DashboardData />;
}

function DashboardData() {
  const queryClient = useQueryClient();
  const { data, error, isPending } = useQuery(getDashboard());
  useEffect(() => subscribeAnalytics(() => {
    // An update can arrive while the first (empty) snapshot is still in flight.
    void queryClient.cancelQueries({ queryKey: getDashboard().queryKey });
    void queryClient.invalidateQueries({ queryKey: analyticsKey });
  }), [queryClient]);
  const root = data?.hubId ?? '';
  const loading = !!data?.ready && !!data.pending && data.pending !== 'limits';
  const rows = useMemo(() => readHistory(data?.history, data?.devices ?? [], root), [data?.history, data?.devices, root]);
  if (data?.ready && !loading && rows.length) return <><ErrorNotice error={error} /><Analysis data={data} rows={rows} root={root} /></>;
  return <div className={styles.dashboard} aria-busy={isPending || loading}>
    <div className={styles.row}><Title order={2}>Dashboard</Title>{data && <Source data={data} />}</div>
    <ErrorNotice error={error} />
    {isPending ? <p role="status" className={styles.empty}>Loading usage…</p>
      : loading ? <LoadingCards data={data} />
      : data?.ready ? <p role="status" className={styles.empty}>No daily history recorded yet.</p>
      : !error && <p role="status" className={styles.empty}>Waiting for usage data from {data?.source || 'Local'}…</p>}
  </div>;
}

const hubName = (data: Dashboard, id: string) => data.hubNames?.[id] ?? id;
const Source = ({ data }: { data: Dashboard }) => <span className={styles.source} title={data.hubId}>{data.hubId ? 'Hub · ' + hubName(data, data.hubId) : data.source}</span>;

function Segment<T extends string>({ label, options, value, onChange }: { label: string; options: [T, string][]; value: T; onChange: (value: T) => void }) {
  return <div className={styles.segment} role="group" aria-label={label}>
    {options.map(([id, text]) => <button key={id} aria-pressed={value === id} onClick={() => onChange(id)}>{text}</button>)}
  </div>;
}

function Analysis({ data, rows, root }: { data: Dashboard; rows: Row[]; root: string }) {
  const [view, setView] = useState(saved);
  const [all, setAll] = useState(false);
  function update(patch: Partial<View>) {
    saved = { ...view, ...patch };
    setView(saved);
    setAll(false);
  }
  const today = dayOf(localDate(new Date()));
  const devices = data.devices ?? [];
  const first = useMemo(() => rows.reduce((day, row) => Math.min(day, row.day), Infinity), [rows]);
  // A single Hub has nothing to compare, unless it is the current filter.
  const visible = dimNames.filter(dim => dim !== 'hub' || !!view.filter.hub || new Set(devices.map(node => hubOf(node, root))).size > 1);
  const by = visible.includes(view.by) ? view.by : 'tool';
  const { metric, filter, days } = view;
  const [from, to] = rangeOf(view, today, first);

  const colors = useMemo(() => Object.fromEntries(dimNames.map(dim => {
    const largest = [...group(rows, dim, [from, to], { ...filter, [dim]: undefined })].sort((a, b) => b[1][metric] - a[1][metric]).slice(0, 5).map(([name]) => name);
    const selected = filter[dim];
    return [dim, assignColors(dim, selected && !largest.includes(selected) ? [...largest, selected] : largest)];
  })) as Record<Dim, Colors>, [rows, from, to, filter, metric]);
  const bars = useMemo(() => barsOf([from, to]), [from, to]);

  function describe(dim: Dim, name: string): Item {
    if (dim === 'tool') return { text: toolName(name), title: name };
    if (dim === 'hub') return { text: hubName(data, name) + (name === root ? ' · Direct' : ''), title: name };
    const node = dim === 'device' ? devices.find(device => device.nodeId === name) : undefined;
    if (!node) return { text: name, title: name };
    const shown = node.nodeName || name, seen = node.lastSeenAt.startsWith('0001-') ? 'Unknown' : new Date(node.lastSeenAt).toLocaleString('en-US', { dateStyle: 'medium', timeStyle: 'short' });
    return {
      text: devices.some(device => device !== node && device.nodeName === shown) ? shown + ' · ' + name : shown,
      note: node.via?.length ? 'via ' + node.via.map(id => hubName(data, id)).join(' → ') : undefined,
      offline: node.status === 'online' ? undefined : node.status + ago(node.lastSeenAt, Date.now()),
      title: [name, node.via?.length ? 'via ' + node.via.join(' → ') : 'Direct', node.status, 'last seen ' + seen].join(' · '),
    };
  }
  const names = (dim: Dim, name: string) => describe(dim, name).text;
  const toggle = (dim: Dim, name: string) => update({ filter: { ...filter, [dim]: filter[dim] === name ? undefined : name } });
  const pickDays = (picked: Range) => days?.[0] === picked[0] && days[1] === picked[1] ? null : picked;
  function pickBars(a: Bar, b: Bar) {
    if (a.month) update({ custom: { range: a.range, label: a.name }, days: null });
    else update({ days: pickDays([Math.min(a.range[0], b.range[0]), Math.max(a.range[1], b.range[1])]) });
  }
  function pickDay(day: number) {
    if (day >= from && day <= to && !bars[0].month) update({ days: pickDays([day, day]) });
    else {
      const start = Math.min(Math.max(first, day - 15), today - 29), range: Range = [start, start + 29];
      update({ custom: { range, label: spanText(range, today) }, days: [day, day] });
    }
  }

  const compared = (dim: Dim, all: Filter) => compare(rows, view, [from, to], first, dim, all);
  const shared = (dim: Dim) => ({ dim, view, ...compared(dim, { ...filter, [dim]: undefined }), colors: colors[dim], today, describe, onToggle: toggle });
  const online = devices.filter(node => (!filter.device || node.nodeId === filter.device) && (!filter.hub || hubOf(node, root) === filter.hub));
  // Only devices that report through a Hub measure their recent speed.
  const rates = online.flatMap(node => node.status === 'online' && node.burnRate ? [node.burnRate.tokensPerMin] : []);
  const now = sum(group(rows, by, days ?? [from, to], filter));

  return <div className={styles.dashboard}>
    <div className={styles.row}>
      <Title order={2}>Dashboard</Title>
      <Source data={data} />
      <span className={styles.live + ' ' + styles.push} aria-label="Live status">
        {rates.length > 0 && <><b>{formatTokens(rates.reduce((a, b) => a + b))}</b> tokens/min now · </>}<b>{online.filter(node => node.status === 'online').length} of {online.length}</b> {online.length === 1 ? 'device' : 'devices'} online
      </span>
      <Segment label="Metric" options={[['tokens', 'Tokens'], ['cost', 'Cost']]} value={metric} onChange={metric => update({ metric })} />
    </div>
    <Conditions view={view} today={today} names={names} update={update} toggle={toggle} />
    <Cards rows={rows} view={view} today={today} first={first} update={update} />
    <div className={styles.grid}>
      <div className={styles.stack}>
        <section className={styles.panel} aria-label="Usage">
          <div className={styles.headline}>
            <div aria-label="Selected usage" role="group">
              <p>{days ? spanText(days, today) : view.custom ? view.custom.label : periods[view.period] + ' · ' + spanText([from, to], today)}</p>
              <Figures entry={now} metric={metric} />
            </div>
            <div className={styles.row}><span className={styles.muted}>View by</span>
              <Segment label="View by" options={visible.map(dim => [dim, dims[dim]])} value={by} onChange={by => update({ by })} /></div>
          </div>
          <Explanation {...{ rows, view, by, now, names, bars, colors: colors[by], toggle }} range={[from, to]} comparison={compared(by, filter)} />
          <UsageChart rows={rows} bars={bars} dim={by} metric={metric} filter={filter} colors={colors[by]} days={days} names={names} onPick={pickBars} />
          <UsageTable key={by} {...shared(by)} all={all} setAll={setAll} />
        </section>
        <Activity rows={rows} filter={filter} metric={metric} today={today} days={days} onPick={pickDay} />
        <TokenBreakdown now={now} />
      </div>
      <div className={styles.side}>
        {visible.filter(dim => dim !== by).map(dim => <SideList key={dim} {...shared(dim)} onOpen={(by, all) => { update({ by }); setAll(all); }} />)}
      </div>
    </div>
  </div>;
}

function Conditions({ view, today, names, update, toggle }: {
  view: View; today: number; names: (dim: Dim, name: string) => string; update: (patch: Partial<View>) => void; toggle: (dim: Dim, name: string) => void;
}) {
  const chips = [
    view.custom && { kind: 'Period', text: view.custom.label, remove: () => update({ custom: null, days: null }) },
    view.days && { kind: 'Day', text: spanText(view.days, today), remove: () => update({ days: null }) },
    ...dimNames.map(dim => {
      const name = view.filter[dim];
      return name && { kind: dims[dim].slice(0, -1), text: names(dim, name), icon: <Icon dim={dim} name={name} size={14} />, remove: () => toggle(dim, name) };
    }),
  ].filter(chip => !!chip);
  return <div className={styles.filters} role="group" aria-label="Selection">
    {chips.length ? <>
      {chips.map(chip => <span key={chip.kind} className={styles.chip}>
        <span>{chip.kind}</span>{'icon' in chip && chip.icon}{chip.text}
        <button aria-label={'Remove ' + chip.kind + ' ' + chip.text} onClick={chip.remove}>×</button>
      </span>)}
      <button className={styles.link} onClick={() => update({ ...initialView, metric: view.metric, by: view.by })}>Clear</button>
    </> : <span className={styles.muted}>All usage. Click any day, tool, model or device to narrow it down.</span>}
  </div>;
}

function Cards({ rows, view, today, first, update }: { rows: Row[]; view: View; today: number; first: number; update: (patch: Partial<View>) => void }) {
  const { metric, filter } = view;
  const total = (range: Range) => sum(group(rows, 'tool', range, filter));
  const isToday = view.days?.[0] === today && view.days[1] === today;
  const recent = Math.min(30, today - first);
  const usual = recent > 0 ? total([today - recent, today - 1])[metric] / recent : 0;
  const used = total([today, today]);
  const card = (name: string, entry: Entry, note: string, pressed: boolean, context: boolean, onClick: () => void) =>
    <button key={name} className={styles.card} aria-pressed={pressed} data-context={context} onClick={onClick}>
      <span>{name}</span><Figures entry={entry} metric={metric} /><small>{note}</small>
    </button>;
  return <div className={styles.cards} role="group" aria-label="Period">
    {card('Today', used, usual ? Math.round(used[metric] / usual * 100) + '% of a usual day' : 'No recent usage', isToday, false,
      () => update({ period: '30d', custom: null, days: isToday ? null : [today, today] }))}
    {periodNames.map(([period, name]) => {
      const range = rangeOf({ period, custom: null }, today, first), entry = total(range);
      const previous = previousOf({ period, custom: null }, range), on = view.period === period && !view.custom;
      const against = period === 'month' ? short(previous[0]) + '\u2060–\u2060' + short(previous[1]).split(' ')[1] : 'previous';
      let note = 'No earlier period';
      if (period === 'all') note = entry.last ? 'since ' + long(firstUse(rows, filter)) : 'No usage';
      else if (previous[0] >= first) {
        const before = total(previous)[metric], ratio = change(entry[metric], before);
        note = ratio === 'new' ? 'vs ' + amount(metric, before) + ' ' + against : ratio + ' vs ' + against;
      }
      return card(name, entry, note, on && !view.days, on && !!view.days && !isToday, () => update({ period, custom: null, days: null }));
    })}
  </div>;
}
const firstUse = (rows: Row[], filter: Filter) =>
  Math.min(...rows.filter(row => dimNames.every(dim => !filter[dim] || row[dim] === filter[dim])).map(row => row.day));

function Explanation({ rows, view, by, now, range, names, bars, colors, toggle, comparison: { now: groups, base } }: {
  rows: Row[]; view: View; by: Dim; now: Entry; range: Range; bars: Bar[]; colors: Colors;
  names: (dim: Dim, name: string) => string; toggle: (dim: Dim, name: string) => void; comparison: ReturnType<typeof compare>;
}) {
  const { metric, days, filter } = view, value = now[metric];
  const missing = undecided(rows, days ?? range, filter, metric);
  const note = missing > 0 && <p className={styles.facts}>Some days are not split by tool and model. Up to {amount(metric, missing)} more may belong here.</p>;
  if (!value) return <><p className={styles.why}>No usage matches this selection.</p><p className={styles.facts}>&nbsp;</p>{note}</>;
  let text = '', lead: [string, number] | undefined, up = true;
  if (base) {
    const before = [...base.values()].reduce((total, amount) => total + amount, 0), ratio = change(value, before);
    const length = range[1] - range[0] + 1;
    const against = days ? days[0] === days[1] ? 'a usual day in this period' : days[1] - days[0] + 1 + ' usual days in this period'
      : view.period === 'month' && !view.custom ? 'the same days last month' : 'the previous ' + length + ' days';
    text = ratio === 'new' ? (days ? 'Far more than ' : 'Almost no usage in ') + against + '.' : ratio + ' compared with ' + against + '.';
    up = value >= before;
    const changes = [...new Set([...groups.keys(), ...base.keys()])].filter(canSelect)
      .map((name): [string, number] => [name, (groups.get(name)?.[metric] ?? 0) - (base.get(name) ?? 0)]);
    if (changes.length > 1) lead = changes.sort((a, b) => up ? b[1] - a[1] : a[1] - b[1])[0];
    if (lead && Math.abs(lead[1]) <= value * .01) lead = undefined;
  } else if (!days) {
    const highest = bars.map(bar => ({ bar, value: sum(group(rows, by, bar.range, filter))[metric] })).sort((a, b) => b.value - a.value)[0];
    text = 'Highest ' + (highest.bar.month ? 'month' : 'day') + ': ' + highest.bar.name + ', ' + amount(metric, highest.value) + '.';
  } else text = 'No other days to compare with.';
  const classified = now.tokens - now.unclassified;
  return <>
    <p className={styles.why}>{text}{lead && <> <button onClick={() => toggle(by, lead[0])}>
      <Named dim={by} name={lead[0]} text={names(by, lead[0])} color={colors.get(lead[0])} size={14} /></button>
      {(up ? ' added the most, +' : ' fell the most, −') + amount(metric, Math.abs(lead[1])) + '.'}</>}</p>
    <p className={styles.facts}>{unitCost(now)} per 1M tokens · Cache hit {cacheHit(now)}
      {now.unclassified > now.tokens * .01 && classified > 0 && ', known for ' + shareText(classified, now.tokens) + ' of tokens'}</p>
    {note}
  </>;
}

function TokenBreakdown({ now }: { now: Entry }) {
  const kinds: [string, number][] = [
    ['Input', now.input], ['Cache read', now.read], ['Cache write', now.write], ['Output', now.output], ['Reasoning', now.reasoning],
    ...(now.unclassified ? [['Not classified', now.unclassified] as [string, number]] : []),
  ];
  return <section className={styles.panel} aria-label="Token breakdown">
    <h3>Token breakdown</h3>
    <div className={styles.breakdown}>{kinds.map(([name, value]) => <div key={name}><span>{name}</span><b title={value.toLocaleString('en-US')}>{mega(value)}</b></div>)}</div>
    <p className={styles.facts}>Reasoning is shown for reference and is not added to the totals.</p>
  </section>;
}
