import type { DayPoint, NodeSummary, TokenBreakdown } from '@bindings/token-monitor-turzx/internal/usage/models';

export function formatTokens(n: number): string {
  if (n >= 1_000_000_000) return `${(n / 1_000_000_000).toFixed(2)}B`;
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}K`;
  return String(Math.round(n));
}

export const formatCost = (usd: number) => '$' + usd.toFixed(2);

export function totalVisibleTokens(tokens: TokenBreakdown): number {
  return tokens.input + tokens.output + tokens.cacheRead + tokens.cacheWrite + (tokens.unclassified ?? 0);
}

export function cacheHit(tokens: TokenBreakdown, places = 0) {
  const inputs = tokens.input + tokens.cacheRead;
  return inputs ? (100 * tokens.cacheRead / inputs).toFixed(places) + '%' : '—';
}

export type Metric = 'tokens' | 'costUsd';
export type Day = { date: string; tokens: number; costUsd: number; recorded: boolean };

// Calendar keys refer to the user's local day. Move between date keys in UTC
// so a daylight saving change cannot duplicate or skip a day.
export function localDate(date: Date) {
  return `${date.getFullYear()}-${String(date.getMonth() + 1).padStart(2, '0')}-${String(date.getDate()).padStart(2, '0')}`;
}
export function offsetDay(key: string, offset: number) {
  const day = new Date(key);
  day.setUTCDate(day.getUTCDate() + offset);
  return day.toISOString().slice(0, 10);
}

export function dailySeries(points: DayPoint[], tool: string, end: string, count: number): Day[] {
  const byDate = new Map(points.map(point => [point.date, point]));
  return Array.from({ length: count }, (_, index) => {
    const date = offsetDay(end, index - count + 1);
    const point = byDate.get(date);
    const entry = tool ? point?.clients?.[tool] : point;
    return { date, recorded: !!entry, tokens: entry ? totalVisibleTokens(entry.tokens) : 0, costUsd: entry?.costUsd ?? 0 };
  });
}

export function belongsTo(node: NodeSummary, hub: string, root: string) {
  if (!hub) return true;
  return hub === root ? !node.via?.length : node.via?.includes(hub) ?? false;
}

// Group by the final hop into the connected Hub. A path like lab → office
// is counted once, under office. The picker also allows selecting lab alone.
export function hubGroups(devices: NodeSummary[], root: string) {
  const groups = new Map<string, {
    id: string; count: number; online: number;
    todayTokens: number; todayCostUsd: number; monthTokens: number; monthCostUsd: number;
    allTimeTokens: number; allTimeCostUsd: number;
  }>();
  for (const device of devices) {
    const id = device.via?.at(-1) || root;
    const group = groups.get(id) ?? {
      id, count: 0, online: 0, todayTokens: 0, todayCostUsd: 0,
      monthTokens: 0, monthCostUsd: 0, allTimeTokens: 0, allTimeCostUsd: 0,
    };
    group.count++;
    if (device.status === 'online') group.online++;
    group.todayTokens += device.todayTokens;
    group.todayCostUsd += device.todayCostUsd;
    group.monthTokens += device.monthTokens;
    group.monthCostUsd += device.monthCostUsd;
    group.allTimeTokens += device.allTimeTokens;
    group.allTimeCostUsd += device.allTimeCostUsd;
    groups.set(id, group);
  }
  return Array.from(groups.values()).sort((a, b) => b.todayCostUsd - a.todayCostUsd || a.id.localeCompare(b.id));
}
