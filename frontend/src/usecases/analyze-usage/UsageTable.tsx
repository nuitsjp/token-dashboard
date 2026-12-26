import { useState } from 'react';
import { GRAY, type Colors } from './brands';
import { Named } from './Named';
import { amount, cacheHit, canSelect, change, dims, otherMetric, shareText, short, sum, unitCost, type Dim, type Entry, type Groups, type View } from './usage';
import styles from './Dashboard.module.css';

export type Item = { text: string; note?: string; offline?: string; title: string };
type Shared = {
  dim: Dim; view: View; now: Groups; base: Map<string, number> | null; colors: Colors; today: number;
  describe: (dim: Dim, name: string) => Item;
  onToggle: (dim: Dim, name: string) => void;
};
const metricName = { tokens: 'Tokens', cost: 'Cost' };

function Label({ dim, name, item, colors }: { dim: Dim; name: string; item: Item; colors: Colors }) {
  return <span className={styles.who}>
    <Named dim={dim} name={name} text={item.text} color={colors.get(name)} />
    {item.note && <small>{item.note}</small>}
    {item.offline && <small className={styles.offline}>{item.offline}</small>}
  </span>;
}

type Sort = 'value' | 'change' | 'other' | 'unit' | 'cache';

export function UsageTable({ dim, view, now, base, colors, today, describe, onToggle, all, setAll }: Shared & { all: boolean; setAll: (all: boolean) => void }) {
  const [sort, setSort] = useState<Sort>('value');
  const { metric } = view, other = otherMetric(metric), selected = view.filter[dim];
  if (!now.size) return <p className={styles.empty}>Remove a filter above or pick another day.</p>;
  const total = sum(now)[metric];
  const keys: Record<Sort, (entry: Entry, name: string) => number> = {
    value: entry => entry[metric],
    change: (entry, name) => base ? entry[metric] - (base.get(name) ?? 0) : entry.last,
    other: entry => entry[other],
    unit: entry => entry.tokens ? entry.cost / entry.tokens : -1,
    cache: entry => entry.input + entry.read ? entry.read / (entry.input + entry.read) : -1,
  };
  const rows = [...now].sort((a, b) => keys[sort](b[1], b[0]) - keys[sort](a[1], a[0]) || a[0].localeCompare(b[0]));
  const top = rows.reduce((largest, [, entry]) => Math.max(largest, entry[metric]), 0);
  const head = (id: Sort, text: string, className?: string) => <th className={className} aria-sort={sort === id ? 'descending' : undefined}>
    <button aria-pressed={sort === id} onClick={() => setSort(id)}>{text}{sort === id && ' ↓'}</button>
  </th>;
  return <>
    <table className={styles.table} aria-label={dims[dim]}>
      <thead><tr>
        <th>{dims[dim].slice(0, -1)}</th>
        <th className={styles.shareColumn}>Share</th>
        {head('value', metricName[metric])}
        {head('change', base ? view.days ? 'vs usual' : 'vs previous' : 'Last used')}
        {head('other', metricName[other], styles.mid)}
        {head('unit', '$ / 1M', styles.wide)}
        {head('cache', 'Cache hit', styles.mid)}
      </tr></thead>
      <tbody>{(all ? rows : rows.slice(0, 7)).map(([name, entry]) => {
        const item = describe(dim, name), enabled = canSelect(name);
        return <tr key={name} data-off={!!selected && selected !== name} data-enabled={enabled} title={item.title}
          onClick={event => { if (enabled && !(event.target as Element).closest('button')) onToggle(dim, name); }}>
          <td><button className={styles.pick} disabled={!enabled} aria-pressed={selected === name} onClick={() => onToggle(dim, name)}>
            <Label dim={dim} name={name} item={item} colors={colors} /></button></td>
          <td className={styles.shareColumn}><div className={styles.meter}>
            <i style={{ width: entry[metric] / (top || 1) * 60 + '%', background: colors.get(name) ?? GRAY }} /><span>{shareText(entry[metric], total)}</span></div></td>
          <td><b>{amount(metric, entry[metric])}</b></td>
          <td>{base ? change(entry[metric], base.get(name) ?? 0) : entry.last === today ? 'Today' : short(entry.last)}</td>
          <td className={styles.mid}>{amount(other, entry[other])}</td>
          <td className={styles.wide}>{unitCost(entry)}</td>
          <td className={styles.mid}>{cacheHit(entry)}</td>
        </tr>;
      })}</tbody>
    </table>
    {rows.length > 7 && <button className={styles.link + ' ' + styles.more} aria-expanded={all} onClick={() => setAll(!all)}>
      {all ? 'Show fewer' : 'Show all ' + rows.length + ' ' + dims[dim].toLowerCase()}</button>}
  </>;
}

export function SideList({ dim, view, now, base, colors, describe, onToggle, onOpen }: Shared & { onOpen: (dim: Dim, all: boolean) => void }) {
  const { metric } = view, selected = view.filter[dim], total = sum(now)[metric];
  const rows = [...now].sort((a, b) => b[1][metric] - a[1][metric] || a[0].localeCompare(b[0]));
  // The selected item stays reachable even when it is not one of the largest.
  const listed = rows.filter(([name], i) => i < 5 || name === selected);
  return <section className={styles.panel} aria-label={dims[dim]}>
    <div className={styles.row}>
      <h3>{dims[dim]}</h3><span className={styles.muted}>{rows.length}</span>
      <button className={styles.link + ' ' + styles.push} onClick={() => onOpen(dim, false)}>View by {dims[dim].toLowerCase()}</button>
    </div>
    <div className={styles.list}>{listed.map(([name, entry]) => {
      const item = describe(dim, name);
      return <button key={name} className={styles.pick} title={item.title} disabled={!canSelect(name)} aria-pressed={selected === name}
        data-off={!!selected && selected !== name} onClick={() => onToggle(dim, name)}>
        <Label dim={dim} name={name} item={{ ...item, note: undefined }} colors={colors} />
        <b>{amount(metric, entry[metric])}</b>
        <i style={{ width: entry[metric] / (rows[0][1][metric] || 1) * 100 + '%', background: colors.get(name) ?? GRAY }} />
        <small>{shareText(entry[metric], total)}{base && ' · ' + change(entry[metric], base.get(name) ?? 0)}</small>
      </button>;
    })}</div>
    {rows.length > listed.length && <button className={styles.link + ' ' + styles.more} onClick={() => onOpen(dim, true)}>{rows.length - listed.length} more</button>}
  </section>;
}
