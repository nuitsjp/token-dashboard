import { useEffect, type KeyboardEvent, type MouseEvent, type ReactNode } from 'react';
import { Events } from '@wailsio/runtime';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Badge, Card, Group, Text } from '@mantine/core';
import type { View as AnalyticsView } from '@bindings/token-monitor-turzx/internal/analytics/models';
import type { NodeSummary, Provider, Window } from '@bindings/token-monitor-turzx/internal/usage/models';
import type { Summary as TraySummary } from '@bindings/token-monitor-turzx/internal/tray/models';
import { analyticsKey, getAnalytics, subscribeAnalytics } from '../../features/analytics/queries';
import { getPreview, previewKey, subscribePreview } from '../../features/display/queries';
import { formatCost as cost, formatTokens as compact, totalVisibleTokens } from '../../features/analytics/metrics';
import { useSettingsDraft } from '../configure-hub/SettingsDraft';
import styles from './DesktopWidget.module.css';

export type WidgetView = 'usage' | 'limits' | 'devices';

function openDashboard() {
  void Events.Emit('widget:open-dashboard', null);
}

function openFromBackground(event: MouseEvent) {
  if (event.target instanceof Element && !event.target.closest('button, a, input, [role="tab"]')) openDashboard();
}

function OpenDashboard() {
  return <button className={styles.expand} type="button" title="Open dashboard" aria-label="Open dashboard" onClick={openDashboard}>
    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <path d="M6 18 18 6M7 6h11v11" />
    </svg>
  </button>;
}

const widgetViews: readonly { id: WidgetView; label: string }[] = [
  { id: 'limits', label: 'Limits' },
  { id: 'usage', label: 'Usage' },
  { id: 'devices', label: 'Devices' },
];

export function normalizeWidgetView(value: unknown): WidgetView {
  return value === 'usage' || value === 'devices' ? value : 'limits';
}

function remaining(window: Window): number | null {
  if (window.remainingPercent != null) return window.remainingPercent;
  if (window.usedPercent != null) return 100 - window.usedPercent;
  return null;
}

function boundedPercent(value: number): number {
  return Math.max(0, Math.min(100, Number.isFinite(value) ? value : 0));
}

function resetLabel(resetsAt: string | null): string | null {
  if (!resetsAt) return null;
  const delta = new Date(resetsAt).getTime() - Date.now();
  if (!Number.isFinite(delta)) return null;
  if (delta <= 0) return 'Due';
  const minutes = Math.ceil(delta / 60_000);
  if (minutes < 60) return `${minutes}m`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h ${minutes % 60}m`;
  return `${Math.floor(hours / 24)}d ${hours % 24}h`;
}

function sparklinePoints(values: number[], width = 136, height = 30): string {
  const finite = values.filter(value => Number.isFinite(value));
  if (finite.length === 0) return '';
  const max = Math.max(...finite);
  const min = Math.min(...finite);
  const range = max - min || 1;
  return finite.map((value, index) => {
    const x = finite.length === 1 ? width / 2 : (index / (finite.length - 1)) * width;
    const y = height - ((value - min) / range) * (height - 4) - 2;
    return `${x.toFixed(1)},${y.toFixed(1)}`;
  }).join(' ');
}

function severityClass(severity: string | undefined): string {
  if (severity === 'critical') return styles.critical;
  if (severity === 'warn') return styles.warn;
  if (severity === 'ok') return styles.ok;
  return styles.unknown;
}

function Sparkline({ values }: { values: number[] }) {
  const points = sparklinePoints(values);
  if (!points) return <div className={styles.sparklineEmpty} aria-hidden="true" />;
  return (
    <svg className={styles.sparkline} viewBox="0 0 136 30" preserveAspectRatio="none" aria-hidden="true">
      <polyline points={points} fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}

function DragHeader({ tray }: { tray?: TraySummary }) {
  const severity = tray?.severity;
  const status = tray?.ready ? `${tray.onlineNodes}/${tray.totalNodes} online` : 'waiting';
  return (
    <div className={styles.dragHeader} style={{ ['--wails-draggable' as string]: 'drag' }}>
      <div className={styles.brand}>
        <svg width="23" height="23" viewBox="0 0 24 24" aria-hidden="true">
          <rect width="24" height="24" rx="7" fill="#65e0b9" />
          <path d="M6 17v-5m6 5V6m6 11V9" stroke="#10231f" strokeWidth="2.5" strokeLinecap="round" />
        </svg>
        <span className={styles.brandName}>Token <span>Dashboard</span></span>
      </div>
      <div className={`${styles.status} ${severityClass(severity)}`}>
        <span className={styles.statusDot} aria-hidden="true" />
        <span>{status}</span>
      </div>
      <OpenDashboard />
    </div>
  );
}

function ViewTabs({ active, onChange }: { active: WidgetView; onChange: (view: WidgetView) => void }) {
  const handleKeyDown = (event: KeyboardEvent<HTMLButtonElement>) => {
    const current = widgetViews.findIndex(view => view.id === active);
    let next = -1;
    if (event.key === 'ArrowRight' || event.key === 'ArrowDown') next = (current + 1) % widgetViews.length;
    if (event.key === 'ArrowLeft' || event.key === 'ArrowUp') next = (current - 1 + widgetViews.length) % widgetViews.length;
    if (event.key === 'Home') next = 0;
    if (event.key === 'End') next = widgetViews.length - 1;
    if (next < 0) return;
    event.preventDefault();
    const view = widgetViews[next].id;
    onChange(view);
    requestAnimationFrame(() => document.getElementById(`widget-tab-${view}`)?.focus());
  };

  return (
    <div className={styles.tabs} role="tablist" aria-label="Desktop widget view">
      {widgetViews.map(view => (
        <button
          key={view.id}
          id={`widget-tab-${view.id}`}
          className={styles.tab}
          type="button"
          role="tab"
          aria-selected={active === view.id}
          aria-controls={`widget-panel-${view.id}`}
          tabIndex={active === view.id ? 0 : -1}
          onClick={() => onChange(view.id)}
          onKeyDown={handleKeyDown}
        >
          {view.label}
        </button>
      ))}
    </div>
  );
}

function Panel({ view, children }: { view: WidgetView; children: ReactNode }) {
  return <section id={`widget-panel-${view}`} className={styles.panel} role="tabpanel" aria-labelledby={`widget-tab-${view}`}>{children}</section>;
}

function EmptyState({ children }: { children: ReactNode }) {
  return <div className={styles.emptyState}><span className={styles.emptyIcon} aria-hidden="true">—</span><span>{children}</span></div>;
}

function UsageView({ analytics }: { analytics?: AnalyticsView }) {
  const tray = analytics?.tray;
  const details = analytics?.details;
  const burn = details?.burnRate;
  const dailyTokens = (details?.daily ?? []).slice(-12).map(day => totalVisibleTokens(day.tokens));
  const tokens = tray?.todayTokens ?? analytics?.periods.today.totalTokens ?? 0;
  const todayCost = tray?.todayCostUsd ?? analytics?.periods.today.costUsd ?? 0;
  const hasData = Boolean(analytics?.ready || tray?.ready);

  if (!hasData) {
    return <Panel view="usage"><EmptyState>Waiting for usage data</EmptyState></Panel>;
  }

  return (
    <Panel view="usage">
      <div className={styles.usageView}>
        <div className={styles.metricGrid}>
          <div className={`${styles.metric} ${styles.metricPrimary}`}>
            <span className={styles.eyebrow}>TODAY COST</span>
            <strong className={styles.metricValue}>{cost(todayCost)}</strong>
            <span className={styles.metricHint}>{compact(tokens)} tokens</span>
          </div>
          <div className={styles.metric}>
            <span className={styles.eyebrow}>BURN RATE</span>
            <strong className={styles.metricValueSmall}>{burn ? `${compact(burn.tokensPerMin)}/min` : '—'}</strong>
            <span className={styles.metricHint}>{burn ? `${cost(burn.costUsdPerHour)}/h` : 'No recent sample'}</span>
          </div>
        </div>
        <div className={styles.trendCard}>
          <div className={styles.trendCopy}>
            <span className={styles.eyebrow}>ACTIVITY</span>
            <span className={styles.trendValue}>{dailyTokens.length} days</span>
          </div>
          <Sparkline values={dailyTokens} />
        </div>
        {tray?.worstLimitRemaining != null && <div className={styles.worstLimit}>
          <span className={styles.truncate} title={tray.worstLimitLabel || 'Lowest remaining limit'}>{tray.worstLimitLabel || 'Lowest remaining limit'}</span>
          <span>{Math.round(tray.worstLimitRemaining)}%</span>
          <div className={styles.worstLimitBar} aria-hidden="true"><span style={{ width: `${boundedPercent(tray.worstLimitRemaining)}%` }} /></div>
        </div>}
      </div>
    </Panel>
  );
}

function LimitRow({ window }: { window: Window }) {
  const value = remaining(window);
  const percent = boundedPercent(value ?? 0);
  const tone = value == null ? styles.unknown : percent <= 5 ? styles.limitCritical : percent <= 20 ? styles.limitWarn : styles.limitGood;
  const reset = resetLabel(window.resetsAt);
  return (
    <div className={styles.limitRow}>
      <span className={styles.truncate} title={window.label || window.kind}>{window.label || window.kind}</span>
      <div className={styles.limitBar} aria-hidden="true"><span className={tone} style={{ width: `${percent}%` }} /></div>
      <span className={`${styles.rowValue} ${tone}`}>{value == null ? '—' : `${Math.round(value)}%`}</span>
      <span className={styles.rowMeta}>{reset ?? '—'}</span>
    </div>
  );
}

function ProviderCard({ provider }: { provider: Provider }) {
  const windows = provider.windows?.filter(window => window.showMeter) ?? [];
  return (
    <article className={styles.providerCard}>
      <div className={styles.providerHeading}>
        <span className={styles.providerName} title={provider.provider}>{provider.provider}</span>
        <span className={styles.providerPlan} title={provider.planLabel || provider.accountLabel}>{provider.planLabel?.replaceAll('_', ' ') || provider.accountLabel || 'Account'}</span>
      </div>
      {windows.length === 0 ? <span className={styles.rowMeta}>No windows reported</span> : <div className={styles.limitRows}>{windows.map((window, index) => <LimitRow key={`${window.kind}-${window.label}-${index}`} window={window} />)}</div>}
    </article>
  );
}

function LimitsView({ analytics }: { analytics?: AnalyticsView }) {
  const providers = analytics?.limits.providers?.filter(provider => provider.windows?.some(window => window.showMeter)) ?? [];
  return (
    <Panel view="limits">
      <div className={styles.limits}>
        <div className={styles.columns}><span>{providers.length} {providers.length === 1 ? 'plan' : 'plans'}</span><span>Remaining</span><span>Resets in</span></div>
        {providers.length === 0 ? <EmptyState>No usage limits reported</EmptyState> : <div className={styles.scrollArea} aria-label="Usage limits list">{providers.map((provider, index) => <ProviderCard key={`${provider.provider}-${provider.accountLabel}-${index}`} provider={provider} />)}</div>}
        {analytics?.tray.ready && <footer className={styles.today}>
          <span>Today</span><strong>{compact(analytics.tray.todayTokens)} tokens</strong><strong>{cost(analytics.tray.todayCostUsd)}</strong>
        </footer>}
      </div>
    </Panel>
  );
}

function nodeIsOnline(node: NodeSummary): boolean {
  return node.status === 'online' || node.status === 'connected';
}

function DevicesView({ analytics }: { analytics?: AnalyticsView }) {
  const nodes = analytics?.details?.nodes ?? [];
  return (
    <Panel view="devices">
      <div className={styles.listView}>
        {nodes.length === 0 ? <EmptyState>No devices reported</EmptyState> : <div className={styles.scrollArea} aria-label="Devices list">{nodes.map(node => {
          const online = nodeIsOnline(node);
          return (
            <article className={styles.deviceRow} key={node.nodeId}>
              <span className={`${styles.deviceDot} ${online ? styles.deviceOnline : styles.deviceOffline}`} aria-hidden="true" />
              <div className={styles.deviceCopy}><strong className={styles.truncate} title={node.nodeName || node.nodeId}>{node.nodeName || node.nodeId}</strong><span className={styles.truncate} title={node.nodeId}>{node.nodeId}</span></div>
              <div className={styles.deviceStat}><strong>{compact(node.todayTokens)}</strong><span>today</span></div>
              <span className={`${styles.deviceStatus} ${online ? styles.deviceOnlineText : styles.deviceOfflineText}`}>{node.status || 'unknown'}</span>
            </article>
          );
        })}</div>}
      </div>
    </Panel>
  );
}

function CompactWidget({ analytics, view, onViewChange }: { analytics?: AnalyticsView; view: WidgetView; onViewChange: (view: WidgetView) => void }) {
  const tray = analytics?.tray;
  return (
    <div className={styles.widget} aria-label="Desktop widget" onDoubleClick={openFromBackground}>
      <DragHeader tray={tray} />
      <ViewTabs active={view} onChange={onViewChange} />
      <main className={styles.content}>
        {view === 'usage' ? <UsageView analytics={analytics} /> : view === 'limits' ? <LimitsView analytics={analytics} /> : <DevicesView analytics={analytics} />}
      </main>
    </div>
  );
}

export function DesktopWidget() {
  const queryClient = useQueryClient();
  const { data: analytics } = useQuery(getAnalytics());
  const draft = useSettingsDraft();
  const mode = draft?.widget.mode ?? 'compact';
  const view = normalizeWidgetView(draft?.widget.view);
  const { data: preview } = useQuery({ ...getPreview(), enabled: mode === 'theme' });

  useEffect(() => {
    const offA = subscribeAnalytics(() => void queryClient.invalidateQueries({ queryKey: analyticsKey }));
    const offD = subscribePreview(() => void queryClient.invalidateQueries({ queryKey: previewKey }));
    return () => {
      offA();
      offD();
    };
  }, [queryClient]);

  if (mode === 'theme') {
    return <Card withBorder padding="xs" className={styles.themeWidget} aria-label="Desktop widget" onDoubleClick={openFromBackground}>
      <Group justify="space-between" mb={4} className={styles.themeHeader} style={{ ['--wails-draggable' as string]: 'drag' }}>
        <Text size="xs" fw={600}>Token Dashboard</Text>
        <Badge size="xs" variant="light" ml="auto">Theme</Badge>
        <OpenDashboard />
      </Group>
      {preview ? (
        <img className={styles.themePreview} src={preview} alt="Desktop widget theme preview" />
      ) : (
        <Text size="xs" c="dimmed">Waiting for preview...</Text>
      )}
    </Card>;
  }

  function changeView(next: WidgetView) {
    if (next !== view) draft?.setWidget({ view: next });
  }

  return <CompactWidget analytics={analytics} view={view} onViewChange={changeView} />;
}
