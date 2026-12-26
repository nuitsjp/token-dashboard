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

type Amounts = Record<'input' | 'output' | 'read' | 'write' | 'reasoning' | 'unclassified' | Metric, number>;
// Keep the compact payload from usage.History. Each run covers one device on one day.
// The day range can be checked once before looking at its tools and models.
export type DayRows = {
  day: number; device: string; hub: string; tools: string[]; models: string[];
  rows: NonNullable<History['rows']>; start: number; end: number;
};
const DATE = 0, DEVICE = 1, TOOL = 2, MODEL = 3, KIND = 4;
const INPUT = 5, OUTPUT = 6, READ = 7, WRITE = 8, REASONING = 9, UNCLASSIFIED = 10, COST = 11;
// Separate tool and model rows describe the same usage twice.
const BOTH = 0, TOOL_ONLY = 1, MODEL_ONLY = 2;
export const hubOf = (node: NodeSummary | undefined, root: string) => node?.via?.at(-1) || root;

export function readHistory(history: History | null | undefined, devices: NodeSummary[], root: string): DayRows[] {
  if (!history) return [];
  const { dates, devices: ids, tools, models, rows } = history;
  if (!dates || !ids || !tools || !models || !rows) return [];
  const days = dates.map(dayOf);
  const hubByDevice = new Map(devices.map(node => [node.nodeId, hubOf(node, root)]));
  const hubs = ids.map(id => hubByDevice.get(id) ?? root);
  const runs: DayRows[] = [];
  for (let start = 0; start < rows.length;) {
    const row = rows[start], date = row[DATE], device = row[DEVICE];
    let end = start + 1;
    while (end < rows.length && rows[end][DATE] === date && rows[end][DEVICE] === device) end++;
    runs.push({ day: days[date], device: ids[device], hub: hubs[device], tools, models, rows, start, end });
    start = end;
  }
  return runs;
}

// ---- Aggregation ----
export type Entry = Amounts & { first: number; last: number };
export type Groups = Map<string, Entry>;
const empty = (): Entry => ({ input: 0, output: 0, read: 0, write: 0, reasoning: 0, unclassified: 0, tokens: 0, cost: 0, first: Infinity, last: 0 });
// Reasoning is displayed separately, not added to totals.
const tokens = (r: number[]) => r[INPUT] + r[OUTPUT] + r[READ] + r[WRITE] + r[UNCLASSIFIED];
function accumulate(to: Entry, r: number[], day: number) {
  to.input += r[INPUT];
  to.output += r[OUTPUT];
  to.read += r[READ];
  to.write += r[WRITE];
  to.reasoning += r[REASONING];
  to.unclassified += r[UNCLASSIFIED];
  to.tokens += tokens(r);
  to.cost += r[COST];
  to.first = Math.min(to.first, day);
  to.last = Math.max(to.last, day);
}

function matchesDevice(batch: DayRows, filter: Filter) {
  return (!filter.device || batch.device === filter.device) && (!filter.hub || batch.hub === filter.hub);
}

// Count separate totals only once. With both filters only joint records qualify.
function selector({ tool, model }: Filter, dim?: Dim) {
  const kind = tool && model ? BOTH : model || (dim === 'model' && !tool) ? MODEL_ONLY : TOOL_ONLY;
  return (batch: DayRows, row: number[]) => (row[KIND] === BOTH || row[KIND] === kind)
    && (!tool || (batch.tools[row[TOOL]] ?? UNATTRIBUTED) === tool)
    && (!model || (batch.models[row[MODEL]] ?? UNATTRIBUTED) === model);
}
function nameIn(batch: DayRows, row: number[], dim: Dim) {
  if (dim === 'tool') return row[KIND] === MODEL_ONLY ? notSplit.tool : batch.tools[row[TOOL]] ?? UNATTRIBUTED;
  if (dim === 'model') return row[KIND] === TOOL_ONLY ? notSplit.model : batch.models[row[MODEL]] ?? UNATTRIBUTED;
  return batch[dim];
}

function addDay(groups: Groups, dim: Dim, batch: DayRows, matches: ReturnType<typeof selector>, entries?: Entry[]) {
  const column = dim === 'tool' ? TOOL : MODEL;
  for (let i = batch.start; i < batch.end; i++) {
    const row = batch.rows[i];
    if (!matches(batch, row)) continue;
    // Tool and model indexes repeat across days. A missing index (-1) can mean
    // either "unattributed" or "not split", so always use its displayed name.
    const index = row[KIND] === BOTH ? row[column] : -1;
    let entry = entries && index >= 0 ? entries[index] : undefined;
    if (!entry) {
      const name = nameIn(batch, row, dim);
      entry = groups.get(name);
      if (!entry) groups.set(name, entry = empty());
      if (entries && index >= 0) entries[index] = entry;
    }
    accumulate(entry, row, batch.day);
  }
}

export function group(rows: DayRows[], dim: Dim, [from, to]: Range, filter: Filter): Groups {
  const out: Groups = new Map(), matches = selector(filter, dim);
  const entries: Entry[] = [];
  for (let i = 0; i < rows.length; i++) {
    const batch = rows[i];
    if (batch.day < from || batch.day > to || !matchesDevice(batch, filter)) continue;
    const indexed = (dim === 'tool' && batch.tools === rows[0].tools) || (dim === 'model' && batch.models === rows[0].models);
    addDay(out, dim, batch, matches, indexed ? entries : undefined);
  }
  return out;
}
export function sum(groups: Groups): Entry {
  const total = empty();
  for (const entry of groups.values()) {
    total.input += entry.input;
    total.output += entry.output;
    total.read += entry.read;
    total.write += entry.write;
    total.reasoning += entry.reasoning;
    total.unclassified += entry.unclassified;
    total.tokens += entry.tokens;
    total.cost += entry.cost;
    total.first = Math.min(total.first, entry.first);
    total.last = Math.max(total.last, entry.last);
  }
  return total;
}
export function byDay(rows: DayRows[], filter: Filter) {
  const out = new Map<number, Entry>(), matches = selector(filter);
  for (let i = 0; i < rows.length; i++) {
    const batch = rows[i];
    if (!matchesDevice(batch, filter)) continue;
    let entry = out.get(batch.day);
    for (let j = batch.start; j < batch.end; j++) {
      const row = batch.rows[j];
      if (!matches(batch, row)) continue;
      if (!entry) out.set(batch.day, entry = empty());
      accumulate(entry, row, batch.day);
    }
  }
  return out;
}

// With a tool and a model selected, the most that days without a joint breakdown could add.
export function undecided(rows: DayRows[], [from, to]: Range, filter: Filter, metric: Metric) {
  if (!filter.tool || !filter.model) return 0;
  const days = new Map<string, Record<'tool' | 'model', number>>();
  for (const batch of rows) {
    if (batch.day < from || batch.day > to || !matchesDevice(batch, filter)) continue;
    for (let i = batch.start; i < batch.end; i++) {
      const row = batch.rows[i];
      if (row[KIND] === BOTH) continue;
      const by = row[KIND] === TOOL_ONLY ? 'tool' : 'model';
      if (nameIn(batch, row, by) !== filter[by]) continue;
      const key = batch.day + ' ' + batch.device, pair = days.get(key) ?? { tool: 0, model: 0 };
      pair[by] += metric === 'tokens' ? tokens(row) : row[COST];
      days.set(key, pair);
    }
  }
  return [...days.values()].reduce((total, batch) => total + Math.min(batch.tool, batch.model), 0);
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
export function compare(rows: DayRows[], view: Pick<View, 'period' | 'custom' | 'days' | 'metric'>, range: Range, first: number, dim: Dim, filter: Filter) {
  const { metric, days } = view, whole = group(rows, dim, range, filter);
  const now = days ? group(rows, dim, days, filter) : whole;
  let base: Map<string, number> | null = null;
  if (days) {
    const from = Math.max(range[0], first), picked = days[1] - days[0] + 1, rest = range[1] - from + 1 - picked;
    if (rest > 0) base = new Map([...whole]
      .map(([name, entry]) => [name, Math.max(0, entry[metric] - (now.get(name)?.[metric] ?? 0)) / rest * picked]));
  } else {
    const previous = previousOf(view, range);
    if (previous[0] >= first) base = new Map([...group(rows, dim, previous, filter)].map(([name, entry]) => [name, entry[metric]]));
  }
  return { now, base, whole };
}

export type Bar = { range: Range; name: string; month: boolean };
export type UsageBar = Bar & { groups: Groups; total: Entry };

// Each day belongs to exactly one bar, including partial months at either end.
export function groupBars(rows: DayRows[], dim: Dim, bars: Bar[], filter: Filter): UsageBar[] {
  const byDate: Groups[] = [], from = bars[0].range[0], matches = selector(filter, dim);
  const columns = bars.map(bar => {
    const groups: Groups = new Map();
    for (let day = bar.range[0]; day <= bar.range[1]; day++) byDate.push(groups);
    return { ...bar, groups };
  });
  for (let i = 0; i < rows.length; i++) {
    const row = rows[i], offset = row.day - from;
    if (offset >= 0 && offset < byDate.length && matchesDevice(row, filter)) addDay(byDate[offset], dim, row, matches);
  }
  return columns.map(bar => ({ ...bar, total: sum(bar.groups) }));
}

export function barsOf([from, to]: Range): Bar[] {
  if (to - from < 93) return Array.from({ length: to - from + 1 }, (_, i) => ({ range: [from + i, from + i], name: short(from + i), month: false }));
  const out: Bar[] = [];
  for (let start = from; start <= to; start = monthStart(start, 1)) {
    out.push({ range: [start, Math.min(monthStart(start, 1) - 1, to)], name: monthName(start), month: true });
  }
  return out;
}

// ---- Text ----
function dateFormatter(options: Intl.DateTimeFormatOptions) {
  const formatter = new Intl.DateTimeFormat('en-US', { ...options, timeZone: 'UTC' });
  return (day: number) => formatter.format(day * DAY);
}
export const short = dateFormatter({ month: 'short', day: 'numeric' });
export const long = dateFormatter({ month: 'short', day: 'numeric', year: 'numeric' });
const monthName = dateFormatter({ month: 'short', year: 'numeric' });
export const spanText = ([a, b]: Range, today: number) => a === b ? (a === today ? 'Today' : short(a)) :
  dateOf(a).getUTCFullYear() === dateOf(b).getUTCFullYear() ? short(a) + ' – ' + short(b) : long(a) + ' – ' + long(b);

export const money = (value: number) => '$' + (value >= 100 ? Math.round(value).toLocaleString('en-US') : value.toFixed(2));
// Tokens are always in millions, so amounts of any size can be compared at a glance.
const millions = [0, 1, 2].map(digits => new Intl.NumberFormat('en-US', { minimumFractionDigits: digits, maximumFractionDigits: digits }));
export function mega(value: number) {
  const m = value / 1e6, digits = m >= 100 || !m ? 0 : m >= 1 ? 1 : 2;
  if (m > 0 && m < .005) return '<0.01M';
  return millions[digits].format(m) + 'M';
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
