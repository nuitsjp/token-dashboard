import { useEffect, useLayoutEffect, useRef, useState, type MouseEvent, type ReactNode } from 'react';
import { Events, Window } from '@wailsio/runtime';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import type { WidgetView as AnalyticsView } from '@bindings/token-monitor-turzx/internal/analytics/models';
import type { NodeSummary } from '@bindings/token-monitor-turzx/internal/usage/models';
import type { ThemeContract, ThemeWindow } from '@bindings/token-monitor-turzx/internal/display/models';
import type { Summary as TraySummary } from '@bindings/token-monitor-turzx/internal/tray/models';
import { getWidget, subscribeUsage } from '../../features/analytics/queries';
import { formatCost as cost, formatTokens as compact, totalVisibleTokens } from '../../features/analytics/metrics';
import { useSettingsDraft } from '../configure-hub/SettingsDraft';
import styles from './DesktopWidget.module.css';

export type WidgetView = 'usage' | 'limits' | 'devices';

function openDashboard() {
  void Events.Emit('widget:open-dashboard', null);
}

function openFromBackground(event: MouseEvent) {
  if (event.target instanceof Element && !event.target.closest('button, a, input, select')) openDashboard();
}

function Chevron() {
  return (
    <svg width="13" height="13" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.45" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <path d="M3.75 6.25 8 10.5l4.25-4.25" />
    </svg>
  );
}

function WindowButtons() {
  const draft = useSettingsDraft();
  const pinned = !draft?.widget.unpinned;
  const label = pinned ? 'Unpin from top' : 'Keep on top';
  return <div className={styles.actions}>
    <button className={styles.pin} type="button" title={label} aria-label={label} aria-pressed={pinned}
      onClick={() => void draft?.setWidget({ unpinned: pinned })}>
      <svg width="14" height="14" viewBox="0 0 24 24" fill={pinned ? 'currentColor' : 'none'} stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
        <path d="M12 17v5M9 3h6l-1 6 3 4H7l3-4z" />
      </svg>
    </button>
    <button className={styles.close} type="button" title="Close widget" aria-label="Close widget" onClick={() => void Window.Close()}>
      <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden>
        <path d="m6 6 12 12M18 6 6 18" />
      </svg>
    </button>
  </div>;
}

// The handle on the edge between the widget and the main window opens and
// collapses the main window. It stays in the same place in both states.
function Rail({ open, onClick }: { open?: boolean; onClick: () => void }) {
  return <button className={styles.rail} type="button" onClick={onClick}>
    <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
      <path d={open ? 'm9.5 7 5 5-5 5' : 'm14.5 7-5 5 5 5'} />
    </svg>
    <span>{open ? 'Collapse' : 'Open dashboard'}</span>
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

const toolIcons = import.meta.glob<string>('../analyze-usage/icons/*.svg', { eager: true, import: 'default' });

// The first word of the provider is the tool, as in "Grok Bot". A provider without
// an icon shows only its name. The native widget follows the same rule in svg.go.
function ToolIcon({ provider, size }: { provider: string; size: number }) {
  const icon = toolIcons[`../analyze-usage/icons/${provider.toLowerCase().split(' ')[0]}.svg`];
  return icon ? <img className={styles.toolIcon} src={icon} width={size} height={size} alt="" /> : null;
}

function limitTone(tone: string) {
  return tone === 'danger' ? styles.limitCritical : tone === 'warning' ? styles.limitWarn : styles.limitGood;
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

function DragHeader({ tray, displayOff }: { tray?: TraySummary; displayOff: boolean }) {
  const severity = tray?.severity;
  const status = displayOff ? 'Display off' : tray?.ready ? `${tray.onlineNodes}/${tray.totalNodes} online` : 'waiting';
  return (
    <div className={styles.dragHeader} style={{ ['--wails-draggable' as string]: 'drag' }}>
      <div className={styles.brand}>
        <svg width="18" height="18" viewBox="0 0 28 28" aria-hidden="true">
          <rect width="28" height="28" rx="8" fill="var(--dashboard-brand)" />
          <path d="M7 18v-5m7 8V7m7 9v-6" stroke="#112922" strokeWidth="3.5" strokeLinecap="round" />
        </svg>
        <span className={styles.brandName}>Token <span>Dashboard</span></span>
      </div>
      <div className={`${styles.status} ${severityClass(severity)}`}>
        <span className={styles.statusDot} aria-hidden="true" />
        <span>{status}</span>
      </div>
      <WindowButtons />
    </div>
  );
}

function Panel({ view, children }: { view: WidgetView; children: ReactNode }) {
  return <section className={styles.panel} aria-label={view}>{children}</section>;
}

function EmptyState({ children }: { children: ReactNode }) {
  return <div className={styles.emptyState}><span className={styles.emptyIcon} aria-hidden="true">—</span><span>{children}</span></div>;
}

function UsageView({ analytics }: { analytics?: AnalyticsView }) {
  const tray = analytics?.tray;
  const burn = analytics?.burnRate;
  const dailyTokens = (analytics?.daily ?? []).map(day => totalVisibleTokens(day.tokens));
  const tokens = tray?.todayTokens ?? 0;
  const todayCost = tray?.todayCostUsd ?? 0;
  const plan = analytics?.plans?.[0];
  const lowest = plan?.windows?.filter(w => w.remainingPercent != null)
    .sort((a, b) => Number(a.remainingPercent) - Number(b.remainingPercent))[0];
  const hasData = tray?.ready;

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
        {plan && lowest && <div className={styles.worstLimit}>
          <span className={styles.truncate} title={lowest.label}><ToolIcon provider={plan.provider} size={16} />{plan.provider} {lowest.label}</span>
          <span>{lowest.percentText}</span>
          <div className={styles.worstLimitBar} aria-hidden="true"><span className={limitTone(lowest.tone)} style={{ width: `${lowest.remainingPercent}%` }} /></div>
        </div>}
      </div>
    </Panel>
  );
}

function LimitRow({ window }: { window: ThemeWindow }) {
  const tone = limitTone(window.tone);
  return (
    <div className={styles.limitRow}>
      <span className={styles.truncate} title={window.label}>{window.label}</span>
      <div className={styles.limitBar} aria-hidden="true"><span className={tone} style={{ width: `${window.remainingPercent ?? 0}%` }} /></div>
      <span className={styles.rowValue} title="Remaining">
        {window.percentText.endsWith('%') ? <>{window.percentText.slice(0, -1)}<small>%</small></> : window.percentText}
      </span>
      <span className={styles.rowMeta} title="Resets in">
        {window.resetText !== '—' && (
          <svg width="11" height="11" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" aria-hidden>
            <circle cx="8" cy="8" r="6.4" />
            <path d="M8 4v4l2.5 1.5" />
          </svg>
        )}
        {window.resetText}
      </span>
    </div>
  );
}

function ProviderCard({ plan }: { plan: ThemeContract }) {
  return (
    <article className={styles.providerCard}>
      <header className={styles.providerHeading}>
        <ToolIcon provider={plan.provider} size={22} />
        <span className={styles.providerName} title={plan.provider}>{plan.provider}</span>
        {plan.plan && <span className={styles.providerPlan} title={plan.plan}>{plan.plan.replaceAll('_', ' ')}</span>}
      </header>
      <div className={styles.allowances}>
        {plan.windows?.map((window, i) => <LimitRow key={window.id + i} window={window} />)}
      </div>
    </article>
  );
}

function LimitsView({ analytics }: { analytics?: AnalyticsView }) {
  const plans = analytics?.plans;
  const list = useRef<HTMLDivElement>(null);
  const more = useRef<HTMLButtonElement>(null);
  const [below, setBelow] = useState<number | 'end' | null>(null);

  useLayoutEffect(() => {
    const area = list.current;
    const button = more.current;
    const panel = area?.parentElement;
    if (!area || !panel || !button) return;
    const headings = Array.from(area.querySelectorAll('header'));
    const update = () => {
      // Compare with the entire panel so the button never causes its own overflow.
      if (area.scrollHeight <= panel.clientHeight + 1) {
        setBelow(null);
        return;
      }
      if (area.scrollHeight - area.clientHeight - area.scrollTop <= 1) {
        setBelow('end');
        return;
      }
      // A partially visible plan can have more limits even if all names are visible.
      const edge = button.getBoundingClientRect().top;
      setBelow(headings.filter(h => h.getBoundingClientRect().bottom > edge).length);
    };
    update();
    area.addEventListener('scroll', update);
    window.addEventListener('resize', update);
    return () => {
      area.removeEventListener('scroll', update);
      window.removeEventListener('resize', update);
    };
  }, [plans]);

  return (
    <Panel view="limits">
      {!plans?.length ? <EmptyState>{analytics?.limitsError ?? (analytics?.contracts?.length ? 'No usage limits selected' : analytics?.loading ? 'Loading usage limits…' : 'No usage limits reported')}</EmptyState> : <>
        <div className={styles.scrollArea} ref={list} aria-label="Usage limits list" tabIndex={0}>
          {plans.map((plan, i) => <ProviderCard key={plan.provider + plan.plan + i} plan={plan} />)}
        </div>
        <button type="button" ref={more} className={styles.more} aria-hidden={below == null}
          data-back={below === 'end'}
          onClick={() => {
            const area = list.current;
            if (!area) return;
            if (below === 'end') {
              area.scrollTo({ top: 0 });
            } else {
              const heading = area.querySelector('header');
              if (heading) area.scrollBy({ top: area.clientHeight - heading.offsetHeight });
            }
          }}>
          <span>
            {below === 'end' ? 'Back to top' : below ? `${below} more ${below === 1 ? 'plan' : 'plans'}` : 'More limits'}
            <Chevron />
          </span>
        </button>
      </>}
    </Panel>
  );
}

function nodeIsOnline(node: NodeSummary): boolean {
  return node.status === 'online' || node.status === 'connected';
}

function DevicesView({ analytics }: { analytics?: AnalyticsView }) {
  const nodes = analytics?.nodes ?? [];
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

function WidgetContent({ analytics, view, onViewChange, hint, onCollapse }: {
  analytics?: AnalyticsView; view: WidgetView; onViewChange: (view: WidgetView) => void; hint?: string; onCollapse?: () => void;
}) {
  const embedded = !!onCollapse;
  const Content = embedded ? 'div' : 'main';
  const tray = hint ? undefined : analytics?.tray;
  return (
    <div className={styles.widget} aria-label="Desktop widget" data-embedded={embedded || undefined} onDoubleClick={embedded ? undefined : openFromBackground}>
      {!embedded && <DragHeader tray={tray} displayOff={!!hint} />}
      <Rail open={embedded} onClick={onCollapse ?? openDashboard} />
      <Content className={styles.content}>
        {hint ? <EmptyState>{hint}</EmptyState> : view === 'usage' ? <UsageView analytics={analytics} />
          : view === 'limits' ? <LimitsView analytics={analytics} /> : <DevicesView analytics={analytics} />}
      </Content>
      <footer className={styles.footer}>
        <div className={styles.viewPicker}>
          <select aria-label="Widget view" value={view} onChange={event => onViewChange(normalizeWidgetView(event.target.value))}>
            {widgetViews.map(item => <option key={item.id} value={item.id}>{item.label}</option>)}
          </select>
          <Chevron />
        </div>
        {tray?.ready && view !== 'usage' && <span className={styles.today} title="Today">
          <span>{compact(tray.todayTokens)} tokens</span>
          <strong>{cost(tray.todayCostUsd)}</strong>
        </span>}
        {!embedded && <span className={styles.grip} aria-hidden="true" />}
      </footer>
    </div>
  );
}

// With onCollapse it is the right column of the main window, without its own title bar.
export function DesktopWidget({ onCollapse, onDrawn }: { onCollapse?: () => void; onDrawn?: () => void }) {
  const queryClient = useQueryClient();
  const draft = useSettingsDraft();
  const hint = draft?.displayOffHint;
  const view = normalizeWidgetView(draft?.widget.view);
  const { data: analytics, isPending } = useQuery({ ...getWidget(), enabled: !hint });

  useEffect(() => {
    if (hint) return;
    return subscribeUsage(() => void queryClient.invalidateQueries({ queryKey: getWidget().queryKey }));
  }, [queryClient, hint]);

  const drawn = !!hint || !isPending;
  useEffect(() => { if (drawn) onDrawn?.(); }, [drawn, onDrawn]);

  function changeView(next: WidgetView) {
    if (next !== view) draft?.setWidget({ view: next });
  }

  return <WidgetContent analytics={analytics} view={view} onViewChange={changeView} hint={hint} onCollapse={onCollapse} />;
}
