import type { History, NodeSummary } from '@bindings/token-monitor-turzx/internal/usage/models';

// Days are numbered from 1970-01-01, so ranges and offsets are plain arithmetic.
const DAY = 864e5;
export type Range = [number, number];
export const dayOf = (key: string) => Date.parse(key) / DAY;
export const dateOf = (day: number) => new Date(day * DAY);
export const weekday = (day: number) => dateOf(day).getUTCDay();

export const dims = { tool: 'Tools', model: 'Models', device: 'Devices', hub: 'Hubs' };
export type Dim = keyof typeof dims;
export type Metric = 'tokens' | 'cost';
export type Filter = Partial<Record<Dim, string>>;

export const UNATTRIBUTED = 'Unattributed', OTHER = 'Other';
const notSplit = { tool: 'Not split by tool', model: 'Not split by model' };
export const canSelect = (name: string) => name !== notSplit.tool && name !== notSplit.model;

const kinds = ['input', 'output', 'read', 'write', 'reasoning', 'unclassified'] as const;
type Amounts = Record<(typeof kinds)[number] | Metric, number>;
// Some days only have separate totals per tool and per model. Those days appear in both forms.
type Attribution = 'both' | 'tool' | 'model';
export type Row = Amounts & { day: number; by: Attribution } & Record<Dim, string>;

export const hubOf = (node: NodeSummary | undefined, root: string) => node?.via?.at(-1) || root;

export function readHistory(history: History | null | undefined, devices: NodeSummary[], root: string): Row[] {
  if (!history) return [];
  const { dates, devices: ids, tools, models, rows } = history;
  if (!dates || !ids || !tools || !models || !rows) return [];
  const days = dates.map(dayOf);
  const hubs = ids.map(id => hubOf(devices.find(node => node.nodeId === id), root));
  return rows.map(row => {
    const [date, device, tool, model, by, input, output, read, write, reasoning, unclassified, cost] = row ?? [];
    return {
      day: days[date], device: ids[device], hub: hubs[device],
      tool: tools[tool] ?? UNATTRIBUTED, model: models[model] ?? UNATTRIBUTED,
      by: (['both', 'tool', 'model'] as const)[by],
      input, output, read, write, reasoning, unclassified, cost,
      // Totals leave out reasoning, like the widget and the USB display.
      tokens: input + output + read + write + unclassified,
    };
  });
}

// ---- Aggregation ----
export type Entry = Amounts & { last: number };
export type Groups = Map<string, Entry>;
const empty = (): Entry => ({ input: 0, output: 0, read: 0, write: 0, reasoning: 0, unclassified: 0, tokens: 0, cost: 0, last: 0 });
function accumulate(to: Entry, row: Amounts & { day?: number; last?: number }) {
  for (const kind of kinds) to[kind] += row[kind];
  to.tokens += row.tokens;
  to.cost += row.cost;
  to.last = Math.max(to.last, row.day ?? row.last ?? 0);
}

// Each amount must be counted once: a day without a joint breakdown contributes either its
// tool rows or its model rows, depending on what is asked. With both filters it cannot be told.
function selector(filter: Filter, dim?: Dim) {
  const by = filter.model || (dim === 'model' && !filter.tool) ? 'model' : 'tool';
  const joint = !!filter.tool && !!filter.model;
  const wanted = Object.entries(filter).filter(([, name]) => name) as [Dim, string][];
  return (row: Row) => (row.by === 'both' || (!joint && row.by === by)) && wanted.every(([key, name]) => row[key] === name);
}
const nameIn = (row: Row, dim: Dim) => (dim === 'tool' && row.by === 'model') || (dim === 'model' && row.by === 'tool') ? notSplit[dim] : row[dim];

export function group(rows: Row[], dim: Dim, [from, to]: Range, filter: Filter): Groups {
  const out: Groups = new Map(), matches = selector(filter, dim);
  for (const row of rows) {
    if (row.day < from || row.day > to || !matches(row)) continue;
    const name = nameIn(row, dim);
    let entry = out.get(name);
    if (!entry) out.set(name, entry = empty());
    accumulate(entry, row);
  }
  return out;
}
export function sum(groups: Groups): Entry {
  const total = empty();
  for (const entry of groups.values()) accumulate(total, entry);
  return total;
}
export function byDay(rows: Row[], filter: Filter) {
  const out = new Map<number, Entry>(), matches = selector(filter);
  for (const row of rows) {
    if (!matches(row)) continue;
    let entry = out.get(row.day);
    if (!entry) out.set(row.day, entry = empty());
    accumulate(entry, row);
  }
  return out;
}

// With a tool and a model selected, the most that days without a joint breakdown could add.
export function undecided(rows: Row[], [from, to]: Range, filter: Filter, metric: Metric) {
  if (!filter.tool || !filter.model) return 0;
  const days = new Map<string, Record<'tool' | 'model', number>>();
  for (const row of rows) {
    if (row.by === 'both' || row.day < from || row.day > to || row[row.by] !== filter[row.by] ||
      (filter.device && row.device !== filter.device) || (filter.hub && row.hub !== filter.hub)) continue;
    const key = row.day + ' ' + row.device, day = days.get(key) ?? { tool: 0, model: 0 };
    day[row.by] += row[metric];
    days.set(key, day);
  }
  return [...days.values()].reduce((total, day) => total + Math.min(day.tool, day.model), 0);
}

// ---- Period ----
export const periods = { '7d': '7 days', '30d': '30 days', '90d': '90 days', month: 'This month', all: 'All time' };
export type Period = keyof typeof periods;
export type View = {
  metric: Metric; by: Dim; period: Period; filter: Filter;
  custom: { range: Range; label: string } | null; // a month or a window opened from the charts
  days: Range | null; // days picked inside the period
};
export const initialView: View = { metric: 'tokens', by: 'tool', period: '30d', custom: null, days: null, filter: {} };

const monthStart = (day: number, offset = 0) => {
  const date = dateOf(day);
  return Date.UTC(date.getUTCFullYear(), date.getUTCMonth() + offset, 1) / DAY;
};
export function rangeOf(view: Pick<View, 'period' | 'custom'>, today: number, first: number): Range {
  if (view.custom) return view.custom.range;
  if (view.period === 'all') return [Math.min(first, today), today];
  if (view.period === 'month') return [monthStart(today), today];
  return [today - Number.parseInt(view.period) + 1, today];
}
// The same length just before, or the same days of the previous month.
export function previousOf(view: Pick<View, 'period' | 'custom'>, [from, to]: Range): Range {
  if (view.period === 'month' && !view.custom) return [monthStart(from, -1), Math.min(monthStart(from, -1) + to - from, from - 1)];
  return [2 * from - to - 1, from - 1];
}

// The base is the previous period, or a usual day around the picked days. It is null
// when the history does not reach back far enough for a fair comparison.
export function compare(rows: Row[], view: View, range: Range, first: number, dim: Dim, filter: Filter) {
  const { metric, days } = view, now = group(rows, dim, days ?? range, filter);
  let base: Map<string, number> | null = null;
  if (days) {
    const from = Math.max(range[0], first), picked = days[1] - days[0] + 1, rest = range[1] - from + 1 - picked;
    if (rest > 0) base = new Map([...group(rows, dim, range, filter)]
      .map(([name, entry]) => [name, Math.max(0, entry[metric] - (now.get(name)?.[metric] ?? 0)) / rest * picked]));
  } else {
    const previous = previousOf(view, range);
    if (previous[0] >= first) base = new Map([...group(rows, dim, previous, filter)].map(([name, entry]) => [name, entry[metric]]));
  }
  return { now, base };
}

export type Bar = { range: Range; name: string; month: boolean };
export function barsOf([from, to]: Range): Bar[] {
  if (to - from < 93) return Array.from({ length: to - from + 1 }, (_, i) => ({ range: [from + i, from + i], name: short(from + i), month: false }));
  const out: Bar[] = [];
  for (let start = from; start <= to; start = monthStart(start, 1)) {
    out.push({ range: [start, Math.min(monthStart(start, 1) - 1, to)], name: monthName(start), month: true });
  }
  return out;
}

// ---- Text ----
const format = (day: number, options: Intl.DateTimeFormatOptions) => dateOf(day).toLocaleDateString('en-US', { ...options, timeZone: 'UTC' });
export const short = (day: number) => format(day, { month: 'short', day: 'numeric' });
export const long = (day: number) => format(day, { month: 'short', day: 'numeric', year: 'numeric' });
const monthName = (day: number) => format(day, { month: 'short', year: 'numeric' });
export const spanText = ([a, b]: Range, today: number) => a === b ? (a === today ? 'Today' : short(a)) :
  dateOf(a).getUTCFullYear() === dateOf(b).getUTCFullYear() ? short(a) + ' – ' + short(b) : long(a) + ' – ' + long(b);

export const money = (value: number) => '$' + (value >= 100 ? Math.round(value).toLocaleString('en-US') : value.toFixed(2));
// Tokens are always in millions, so amounts of any size can be compared at a glance.
export function mega(value: number) {
  const m = value / 1e6, digits = m >= 100 || !m ? 0 : m >= 1 ? 1 : 2;
  if (m > 0 && m < .005) return '<0.01M';
  return m.toLocaleString('en-US', { minimumFractionDigits: digits, maximumFractionDigits: digits }) + 'M';
}
export const amount = (metric: Metric, value: number) => metric === 'cost' ? money(value) : mega(value);
export const otherMetric = (metric: Metric): Metric => metric === 'cost' ? 'tokens' : 'cost';
export function change(now: number, before: number) {
  if (!now) return '—';
  if (before < now * .004) return 'new';
  const ratio = now / before;
  if (ratio >= 2) return '↑ ' + ratio.toFixed(1) + '×';
  if (ratio >= 1.005) return '↑ ' + Math.round((ratio - 1) * 100) + '%';
  return ratio > .995 ? '±0%' : '↓ ' + Math.round((1 - ratio) * 100) + '%';
}
export const shareText = (value: number, total: number) => !total ? '—' : value / total < .005 ? '<1%' : Math.round(value / total * 100) + '%';
export const cacheHit = ({ input, read }: Entry) => input + read ? Math.round(read / (input + read) * 100) + '%' : '—';
export const unitCost = ({ cost, tokens }: Entry) => tokens ? money(cost / (tokens / 1e6)) : '—';

export function ago(at: string, now: number) {
  const minutes = Math.floor((now - Date.parse(at)) / 60_000);
  if (!(minutes >= 0) || at.startsWith('0001-')) return '';
  const [value, unit] = minutes < 60 ? [minutes, 'min'] : minutes < 1440 ? [Math.floor(minutes / 60), 'hour'] : [Math.floor(minutes / 1440), 'day'];
  return ' ' + value + ' ' + unit + (unit === 'min' || value === 1 ? '' : 's');
}

// Round axis steps with at most five of them.
export function axis(highest: number): number[] {
  if (!highest) return [0];
  const unit = 10 ** Math.floor(Math.log10(highest));
  const step = [.1, .2, .25, .5, 1, 2].map(n => n * unit).find(n => highest / n <= 5) ?? 2 * unit;
  return Array.from({ length: Math.ceil(highest / step - 1e-9) + 1 }, (_, i) => i * step);
}
