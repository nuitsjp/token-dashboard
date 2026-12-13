import { createContext, useContext, useState, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import type { NotificationConfig, RolesSave, View, WidgetConfig } from '@bindings/token-monitor-turzx/internal/settings/models';
import type { Presentation, ServiceContent } from '@bindings/token-monitor-turzx/internal/display/models';
import { getSettings, useSaveSettings } from '../../features/settings/queries';
import { ErrorNotice } from '../../shared/ErrorNotice';
import { publicError } from '../../shared/errors';
import { useDraftDirty } from '../../shared/ExitContext';

type Scope = 'connection' | 'display' | 'service-interval';
type DisplayChange = {
  display?: string;
  style?: string;
  cycle?: boolean;
  cycleSeconds?: number;
  serviceCycleSeconds?: number;
  awayMinutes?: number;
  presentation?: Presentation;
  widget?: WidgetConfig;
  notifications?: NotificationConfig;
};
export const automatic = '__automatic__';

function hubURL(value: string) {
  return value.trim().replace(/\/$/, '');
}

function preferSharedHub(view: View) {
  // Once both URLs are configured, only the user's choice links them.
  return !view.url || !view.roles?.upstreamUrl || view.roles.useDisplayHub;
}

function useDraft(saved: View) {
  const save = useSaveSettings();
  const [source, setSource] = useState(saved.source || 'Local');
  const [url, setURL] = useState(saved.url);
  const [token, setToken] = useState('');

  // Independent Node & Sync role drafts on Connection page.
  const [collectorEnabled, setCollectorEnabled] = useState(saved.roles?.collectorEnabled ?? true);
  const [collectLimits, setCollectLimits] = useState(saved.roles?.collectLimits ?? true);
  const [nodeId, setNodeId] = useState(saved.roles?.nodeId ?? '');
  const [nodeName, setNodeName] = useState(saved.roles?.nodeName ?? '');
  const [hubEnabled, setHubEnabled] = useState(saved.roles?.hubEnabled ?? false);
  const [hubId, setHubId] = useState(saved.roles?.hubId ?? '');
  const [hubListen, setHubListen] = useState(saved.roles?.hubListen || '0.0.0.0:17321');
  const [hubIngestToken, setHubIngestToken] = useState('');
  const [hubReadToken, setHubReadToken] = useState('');
  const [upstreamEnabled, setUpstreamEnabled] = useState(saved.roles?.upstreamEnabled ?? false);
  const [upstreamUrl, setUpstreamUrl] = useState(saved.roles?.upstreamUrl ?? '');
  const [upstreamToken, setUpstreamToken] = useState('');
  // Offer a single URL on first setup, but never silently redirect a configured sender.
  const [useDisplayHub, setUseDisplayHub] = useState(preferSharedHub(saved));
  const sameURL = !!url.trim() && hubURL(url) === hubURL(upstreamUrl);
  // In Local mode keep the preference only for the saved pair, never a hidden display edit.
  const shared = source === 'Hub' && useDisplayHub;
  const sharePreference = shared || (useDisplayHub && !!saved.url && hubURL(upstreamUrl) === saved.url);
  const destination = shared ? url : upstreamUrl;
  const destinationChanged = hubURL(destination) !== (saved.roles?.upstreamUrl ?? '');

  const [pending, setPending] = useState<DisplayChange>({});
  const [done, setDone] = useState(false);
  const [failed, setFailed] = useState<Scope | null>(null);

  const rolesDirty =
    collectorEnabled !== (saved.roles?.collectorEnabled ?? true) ||
    collectLimits !== (saved.roles?.collectLimits ?? true) ||
    nodeId !== (saved.roles?.nodeId ?? '') ||
    nodeName !== (saved.roles?.nodeName ?? '') ||
    hubEnabled !== (saved.roles?.hubEnabled ?? false) ||
    hubId !== (saved.roles?.hubId ?? '') ||
    hubListen !== (saved.roles?.hubListen || '0.0.0.0:17321') ||
    hubIngestToken !== '' ||
    hubReadToken !== '' ||
    upstreamEnabled !== (saved.roles?.upstreamEnabled ?? false) ||
    (upstreamEnabled && (
      sharePreference !== (saved.roles?.useDisplayHub ?? false) ||
      destination !== (saved.roles?.upstreamUrl ?? '') ||
      upstreamToken !== ''
    ));

  const connectionDirty = source !== (saved.source || 'Local') || (source === 'Hub' && (url !== saved.url || token !== '')) || rolesDirty;
  useDraftDirty(connectionDirty);
  const edit = <T,>(set: (value: T) => void) => (value: T) => { set(value); setDone(false); };
  function changeDestination(next: string) {
    if (next !== destination) setUpstreamToken('');
  }

  async function submitConnection() {
    setDone(false);
    setFailed(null);
    const roles: RolesSave | undefined = rolesDirty || upstreamEnabled ? {
      collectorEnabled,
      collectLimits,
      nodeId,
      nodeName,
      hubEnabled,
      hubId,
      hubListen,
      hubIngestToken: hubEnabled ? hubIngestToken : '',
      hubReadToken: hubEnabled ? hubReadToken : '',
      upstreamEnabled,
      useDisplayHub: sharePreference,
      upstreamUrl: shared ? '' : upstreamUrl,
      upstreamToken: upstreamEnabled ? upstreamToken : '',
    } : undefined;
    try {
      const view = await save.mutateAsync({
        source, url, token,
        displayID: saved.displayID, limitStyle: saved.limitStyle,
        cycle: saved.cycle, cycleSeconds: saved.cycleSeconds,
        serviceCycleSeconds: saved.serviceCycleSeconds, awayMinutes: saved.awayMinutes,
        presentation: saved.presentation,
        roles,
      });
      setSource(view.source || 'Local');
      setURL(view.url);
      setToken('');
      if (view.roles) {
        setCollectorEnabled(view.roles.collectorEnabled);
        setCollectLimits(view.roles.collectLimits);
        setNodeId(view.roles.nodeId);
        setNodeName(view.roles.nodeName);
        setHubEnabled(view.roles.hubEnabled);
        setHubId(view.roles.hubId);
        setHubListen(view.roles.hubListen);
        setUpstreamEnabled(view.roles.upstreamEnabled);
        setUpstreamUrl(view.roles.upstreamUrl);
        setUseDisplayHub(preferSharedHub(view));
      }
      setHubIngestToken('');
      setHubReadToken('');
      setUpstreamToken('');
      setDone(true);
    } catch { setFailed('connection'); }
  }

  async function applyDisplay(change: DisplayChange) {
    setPending(change);
    setFailed(null);
    try {
      await save.mutateAsync({
        source: saved.source || 'Local', url: saved.url, token: '',
        displayID: change.display === undefined ? saved.displayID : change.display === automatic ? '' : change.display,
        limitStyle: change.style ?? saved.limitStyle,
        cycle: change.cycle ?? saved.cycle, cycleSeconds: change.cycleSeconds ?? saved.cycleSeconds,
        serviceCycleSeconds: change.serviceCycleSeconds ?? saved.serviceCycleSeconds,
        awayMinutes: change.awayMinutes ?? saved.awayMinutes,
        presentation: change.presentation ?? saved.presentation,
        widget: change.widget,
        notifications: change.notifications,
      });
      return true;
    } catch {
      setFailed(change.serviceCycleSeconds === undefined ? 'display' : 'service-interval');
      return false;
    } finally { setPending({}); }
  }

  function setPresentation(change: Partial<Presentation>) {
    if (saved.presentation) void applyDisplay({ presentation: { ...structuredClone(saved.presentation), ...change } });
  }
  function setService(id: string, change: Partial<ServiceContent>) {
    if (!saved.presentation) return;
    const presentation = structuredClone(saved.presentation);
    presentation.services ??= {};
    const current = presentation.services[saved.source] ?? {};
    const value = current[id] ?? { enabled: true, content: 'Both' };
    current[id] = { ...value, ...change };
    presentation.services[saved.source] = current;
    void applyDisplay({ presentation });
  }

  const currentWidget: WidgetConfig = pending.widget ?? saved.widget ?? { enabled: false, mode: 'compact', view: 'limits' };
  const currentNotifications: NotificationConfig = pending.notifications ?? saved.notifications ?? {
    enabled: true, limitWarnPercent: 20, limitCriticalPercent: 5, notifyReset: true, soundEnabled: false, dailyCostLimitUsd: 0, nodeOfflineMinutes: 10,
  };

  return {
    saved, source, url, token, connectionDirty, done,
    collectorEnabled, collectLimits, nodeId, nodeName,
    hubEnabled, hubId, hubListen, hubIngestToken, hubReadToken,
    upstreamEnabled, upstreamUrl, upstreamToken, shared, destinationChanged,
    sameHub: source === 'Hub' && (shared || sameURL),
    setCollectorEnabled: edit(setCollectorEnabled),
    setCollectLimits: edit(setCollectLimits),
    setNodeId: edit(setNodeId),
    setNodeName: edit(setNodeName),
    setHubEnabled: edit(setHubEnabled),
    setHubId: edit(setHubId),
    setHubListen: edit(setHubListen),
    setHubIngestToken: edit(setHubIngestToken),
    setHubReadToken: edit(setHubReadToken),
    setUpstreamEnabled: edit(setUpstreamEnabled),
    setUseDisplayHub: edit((value: boolean) => {
      changeDestination(value ? url : upstreamUrl);
      setUseDisplayHub(value);
    }),
    setUpstreamUrl: edit((value: string) => {
      changeDestination(value);
      setUpstreamUrl(value);
    }),
    setUpstreamToken: edit(setUpstreamToken),
    display: pending.display ?? (saved.displayID || automatic),
    style: pending.style ?? (saved.limitStyle || 'Gauges'),
    cycle: pending.cycle ?? saved.cycle,
    cycleSeconds: saved.cycleSeconds,
    serviceCycleSeconds: saved.serviceCycleSeconds,
    awayMinutes: saved.awayMinutes,
    widget: currentWidget,
    notifications: currentNotifications,
    setSource: edit((value: string) => {
      if (source === 'Local' && value === 'Hub' && url && upstreamUrl && !sameURL) {
        setUseDisplayHub(false);
      } else if (upstreamEnabled && value === 'Local' && shared && !upstreamUrl) {
        setUpstreamUrl(url);
      } else if (upstreamEnabled && value === 'Hub' && useDisplayHub && !url) {
        setURL(upstreamUrl);
      } else {
        changeDestination(value === 'Hub' && useDisplayHub ? url : upstreamUrl);
      }
      setSource(value);
    }),
    setURL: edit((value: string) => { if (shared) changeDestination(value); setURL(value); }),
    setToken: edit(setToken),
    setDisplay: (display: string) => void applyDisplay({ display }),
    setStyle: (style: string) => void applyDisplay({ style }),
    setCycle: (cycle: boolean) => void applyDisplay({ cycle }),
    setCycleSeconds: (cycleSeconds: number) => void applyDisplay({ cycleSeconds }),
    setServiceCycleSeconds: (serviceCycleSeconds: number) => void applyDisplay({ serviceCycleSeconds }),
    setAwayMinutes: (awayMinutes: number) => void applyDisplay({ awayMinutes }),
    setWidget: (change: Partial<WidgetConfig>) => applyDisplay({ widget: { ...currentWidget, ...change } }),
    setNotifications: (change: Partial<NotificationConfig>) => void applyDisplay({ notifications: { ...currentNotifications, ...change } }),
    setPresentation, setService,
    serviceLayout: saved.themes?.find(theme => theme.id === (pending.style ?? saved.limitStyle))?.dataLayout.startsWith('service-') ?? false,
    saving: save.isPending,
    errorFor: (scope: Scope) => failed === scope ? save.error : null,
    fields: save.error ? publicError(save.error).fieldErrors ?? {} : {},
    submitConnection: () => void submitConnection(),
  };
}

export type Draft = ReturnType<typeof useDraft>;
const Context = createContext<Draft | null>(null);

function Provider({ saved, children }: { saved: View; children: ReactNode }) {
  return <Context.Provider value={useDraft(saved)}>{children}</Context.Provider>;
}

export function SettingsDraftProvider({ children }: { children: ReactNode }) {
  const settings = useQuery(getSettings());
  if (settings.data) return <Provider saved={settings.data}>{children}</Provider>;
  return <Context.Provider value={null}><ErrorNotice error={settings.error} />{children}</Context.Provider>;
}

export const useSettingsDraft = () => useContext(Context);
