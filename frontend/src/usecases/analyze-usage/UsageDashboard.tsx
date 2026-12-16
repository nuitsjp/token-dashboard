import type { Details, Period, Stats, TokenBreakdown } from '@bindings/token-monitor-turzx/internal/usage/models';
import { useEffect, useState } from 'react';
import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query';
import { Select, Title } from '@mantine/core';
import { analyticsKey, getDashboard, subscribeAnalytics } from '../../features/analytics/queries';
import { ErrorNotice } from '../../shared/ErrorNotice';
import { useSettingsDraft } from '../configure-hub/SettingsDraft';
import { Activity } from './Activity';
import { Comparison } from './Comparison';
import { belongsTo, cacheHit, formatCost, formatTokens } from '../../features/analytics/metrics';
import styles from './Dashboard.module.css';

function PeriodTotal({ period, name, label }: { period: Period; name: string; label: string }) {
  return <div aria-label={label}>
    <span>{name}</span>
    <strong>{formatCost(period.costUsd)}</strong>
    <small title={period.totalTokens.toLocaleString() + ' tokens'}>{formatTokens(period.totalTokens)} tokens</small>
  </div>;
}

function Summary({ stats }: { stats: Stats }) {
  const { periods, details } = stats;
  const burn = details?.burnRate;
  return <section className={styles.summary} aria-label="Usage summary">
    <PeriodTotal name="Today" label="Today usage" period={periods.today} />
    <PeriodTotal name="This month" label="Month usage" period={periods.month} />
    <PeriodTotal name="All time" label="All-time usage" period={periods.allTime} />
    <div aria-label="Burn rate">
      <span>Burn rate</span>
      <strong>{burn ? formatTokens(burn.tokensPerMin) + '/min' : '—'}</strong>
      <small>{burn ? formatCost(burn.costUsdPerHour) + '/hr' : 'No recent sample'}</small>
    </div>
    <div aria-label="Cache and nodes">
      <span>Cache hit rate</span>
      <strong>{details ? cacheHit(details.tokens, 1) : '—'}</strong>
      <small>Nodes online: {details?.onlineNodes ?? 0} / {details?.totalNodes ?? 0}</small>
    </div>
  </section>;
}

function LoadingSummary({ stats, stage }: { stats: Stats; stage: string }) {
  const cached = stage === 'cached';
  const today = stage === 'today';
  const message = cached ? 'Showing the last snapshot · Refreshing usage…'
    : today ? 'Today is provisional · Reading full history and calculating costs…'
    : stage === 'discovering' ? 'Discovering AI tools…' : 'Loading usage history…';
  return <>
    <div className={styles.summary}>
      {(['today', 'month', 'allTime', 'burn', 'cache'] as const).map((key, index) => {
        const name = ['Today', 'This month', 'All time', 'Burn rate', 'Cache hit rate'][index];
        if (cached && key !== 'burn' && key !== 'cache') {
          return <PeriodTotal key={key} period={stats.periods[key]} name={name} label={name + ' (last snapshot)'} />;
        }
        if (today && key === 'today') {
          return <div key={key} aria-label="Today provisional">
            <span>Today · provisional</span>
            <strong>{formatTokens(stats.periods.today.totalTokens)} tokens</strong>
            <i className={styles.skeleton} aria-hidden />
          </div>;
        }
        return <div key={key} aria-hidden><span>{name}</span><i className={styles.skeleton} /><i className={styles.skeleton} /></div>;
      })}
    </div>
    <p role="status" className={styles.loading}>{message}</p>
  </>;
}

function UsageLimits({ stats }: { stats: Stats }) {
  const providers = stats.limits.providers?.filter(p => p.windows?.some(w => w.showMeter)) ?? [];
  return <section className={styles.panel} aria-label="Usage limits overview">
    <div className={styles.panelHead}><h3>Usage limits</h3><span className={styles.count}>{providers.length}</span></div>
    {!providers.length ? <p className={styles.empty}>No usage limits reported.</p> :
      <div className={styles.limits}>
        {providers.map((provider, i) => <div key={provider.provider + i}>
          <div className={styles.provider}>
            <b>{provider.provider}</b>
            {provider.planLabel && <span>{provider.planLabel}</span>}
          </div>
          {provider.accountLabel && <small title={provider.accountLabel}>{provider.accountLabel}</small>}
          {provider.windows?.filter(w => w.showMeter).map((window, j) => {
            const remaining = window.remainingPercent ?? (window.usedPercent == null ? null : 100 - window.usedPercent);
            return <div key={window.kind + j} className={styles.limit}>
              <div>
                <span>{window.label || window.kind}</span>
                <b>{remaining == null ? 'Unknown' : Math.round(remaining) + '% left'}</b>
              </div>
              {remaining != null && <progress max={100} value={remaining} aria-label={provider.provider + ' ' + (window.label || window.kind)}
                data-level={window.tone} />}
              {window.resetsAt && <small>Resets {new Date(window.resetsAt).toLocaleString('en-US',
                { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' })}</small>}
            </div>;
          })}
        </div>)}
      </div>}
  </section>;
}

function Ranking({ details, models }: { details: Details; models: boolean }) {
  const [all, setAll] = useState(false);
  const rows = models ? details.models?.map(row => ({ ...row, name: row.modelId })) ?? []
    : details.clients?.map(row => ({ ...row, name: row.client })) ?? [];
  const title = models ? 'Models' : 'Tools';
  return <section className={styles.panel} aria-label={title + ' breakdown'}>
    <div className={styles.panelHead}>
      <h3>{title} <span className={styles.count}>{rows.length}</span></h3>
      <span className={styles.note}>All time</span>
    </div>
    {!rows.length ? <p className={styles.empty}>No breakdown reported.</p> : <>
      <div className={styles.tableWrap}>
        <table className={styles.rank}>
          <thead><tr>
            <th>{models ? 'Model' : 'Tool'}</th><th>Tokens</th><th>Cache hit</th><th aria-sort="descending">Cost ↓</th>
          </tr></thead>
          <tbody>
            {(all ? rows : rows.slice(0, 6)).map(row => <tr key={row.name}>
              <td title={row.name}>{row.name}</td>
              <td title={row.totalTokens.toLocaleString()}>{formatTokens(row.totalTokens)}</td>
              <td>{cacheHit(row.tokens)}</td>
              <td><b>{formatCost(row.costUsd)}</b></td>
            </tr>)}
          </tbody>
        </table>
      </div>
      {rows.length > 6 && <button className={styles.more} aria-expanded={all} onClick={() => setAll(!all)}>
        {all ? 'Show fewer' : 'View all ' + rows.length + ' ' + title.toLowerCase()}
      </button>}
    </>}
  </section>;
}

function Breakdown({ tokens }: { tokens: TokenBreakdown }) {
  const values = [
    ['Input', tokens.input], ['Output', tokens.output], ['Cache read', tokens.cacheRead], ['Cache write', tokens.cacheWrite],
    ['Unclassified', tokens.unclassified ?? 0], ['Reasoning', tokens.reasoning],
  ] as const;
  return <section className={styles.panel} aria-label="Token breakdown">
    <div className={styles.panelHead}><h3>Token breakdown</h3><span className={styles.note}>All time</span></div>
    <div className={styles.breakdown}>
      {values.map(([name, count]) => <div key={name}><span>{name}</span><b title={count.toLocaleString()}>{formatTokens(count)}</b></div>)}
    </div>
    <p className={styles.note}>Totals include unclassified tokens. Reasoning is shown separately.</p>
  </section>;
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
  const [hub, setHub] = useState('');
  const [device, setDevice] = useState('');
  const { data, error, isPlaceholderData, isPending } = useQuery({ ...getDashboard(hub, device), placeholderData: keepPreviousData });
  useEffect(() => subscribeAnalytics(() => {
    // An update can arrive while the first (empty) snapshot is still in flight.
    void queryClient.cancelQueries({ queryKey: getDashboard(hub, device).queryKey });
    void queryClient.invalidateQueries({ queryKey: analyticsKey });
  }), [queryClient, hub, device]);
  const stats = data?.stats;
  const details = stats?.details;
  const devices = data?.devices ?? [];
  const root = data?.hubId ?? '';
  const hops = [...new Set(devices.flatMap(node => node.via ?? []))].sort();
  const available = devices.filter(node => belongsTo(node, hub, root));
  const scoped = !!hub || !!device;
  function changeHub(value: string) {
    setHub(value);
    setDevice('');
  }
  return <div className={styles.dashboard} aria-busy={isPending || isPlaceholderData || !!data?.pending}>
    <div className={styles.head}>
      <div className={styles.title}>
        <Title order={2}>Dashboard</Title>
        {data && <span title={root}>{root ? 'Hub · ' + root : data.source}</span>}
      </div>
      <div className={styles.controls}>
        {scoped && <button className={styles.clear} onClick={() => changeHub('')}>Clear filters</button>}
        {root && <>
          <Select aria-label="Filter by hub" size="sm" w={170} allowDeselect={false} value={hub}
            data={[{ value: '', label: 'All hubs' },
              ...(devices.some(node => !node.via?.length) ? [{ value: root, label: root + ' · Direct' }] : []),
              ...hops.map(id => ({ value: id, label: id }))]}
            onChange={value => changeHub(value ?? '')} />
          <Select aria-label="Filter by device" size="sm" w={190} allowDeselect={false} value={device}
            data={[{ value: '', label: 'All devices' }, ...available.map(node => ({
              value: node.nodeId, label: node.nodeName && node.nodeName !== node.nodeId ? node.nodeName + ' · ' + node.nodeId : node.nodeId,
            }))]} onChange={value => setDevice(value ?? '')} />
        </>}
      </div>
    </div>
    <ErrorNotice error={error} />
    {isPending || isPlaceholderData ? <p role="status" className={styles.empty}>Loading usage…</p> :
      !stats ? !error && <p role="status" className={styles.empty}>
        {scoped ? 'No data for this selection. Clear filters to see all devices.' :
          'Waiting for usage data from ' + (data?.source || 'Local') + '…'}
      </p> : <>
        {data.pending && data.pending !== 'limits' ? <LoadingSummary stats={stats} stage={data.pending} /> :
          <Summary stats={stats} />}
        <div className={details ? styles.primary : undefined}>
          {details && <Activity key={root + '/' + hub + '/' + device} details={details} />}
          {data.pending === 'limits' ? <p role="status" className={styles.loading}>Loading usage limits…</p> :
            data.pending && !stats.limits.providers?.length ?
              <section className={styles.panel} aria-hidden><h3>Usage limits</h3><i className={styles.skeleton} /></section> :
              <UsageLimits stats={stats} />}
        </div>
        {details && <>
          <Comparison devices={devices} visible={details.nodes ?? []} root={root} selectHub={changeHub} selectDevice={setDevice} />
          <div className={styles.rankings}>
            <Ranking details={details} models={false} />
            <Ranking details={details} models />
          </div>
          <Breakdown tokens={details.tokens} />
        </>}
      </>}
  </div>;
}
