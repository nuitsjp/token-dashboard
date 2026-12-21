import { createContext, useContext, useState, type ReactNode } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { NotificationConfig, RolesSave, View, WidgetConfig } from '@bindings/token-monitor-turzx/internal/settings/models';
import type { Presentation, ServiceContent } from '@bindings/token-monitor-turzx/internal/display/models';
import { getHubAccess, getSettings, useSaveSettings } from '../../features/settings/queries';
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
  screenProtection?: boolean;
  presentation?: Presentation;
  widget?: WidgetConfig;
  notifications?: NotificationConfig;
};
export const automatic = '__automatic__';

function hubURL(value: string) {
  return value.trim().replace(/\/$/, '');
}

// All windows show the saved state until the Connection preview is applied.
function displayOffHint(saved: View) {
  const roles = saved.roles;
  if (!roles || roles.displayEnabled) return;
  if (!roles.collectorEnabled && !roles.hubEnabled) {
    return 'In Connection → This PC, enable Collector or Hub, then turn on Display and save.';
  }
  if (!roles.hubEnabled && roles.upstreamEnabled &&
    (!saved.tokenSet || hubURL(roles.upstreamUrl) !== hubURL(saved.url))) {
    return 'In Connection → This PC, add a read token, turn on Display and save.';
  }
  return 'In Connection → This PC, turn on Display and save.';
}

function useDraft(saved: View) {
  const save = useSaveSettings();
  const [preferLocal, setPreferLocal] = useState(saved.source === 'Local' && !!saved.roles?.hubEnabled);
  const [displayRequested, setDisplayRequested] = useState(saved.roles?.displayEnabled ?? true);
  const [hubName, setHubName] = useState(saved.roles?.hubName ?? '');
  const [token, setToken] = useState('');

  const [collectorEnabled, setCollectorEnabled] = useState(saved.roles?.collectorEnabled ?? true);
  const collectLimits = saved.roles?.collectLimits ?? true;
  const nodeId = saved.roles?.nodeId ?? '';
  const [nodeName, setNodeName] = useState(saved.roles?.nodeName ?? '');
  const [hubEnabled, setHubEnabled] = useState(saved.roles?.hubEnabled ?? false);
  const hubId = saved.roles?.hubId ?? '';
  const [hubListen, setHubListen] = useState(saved.roles?.hubListen || '0.0.0.0:17321');
  const [profiles, setProfiles] = useState(saved.roles?.firewallProfiles ?? 2);
  const client = useQueryClient();
  const firewall = useMutation({
    mutationFn: () => getHubAccess(true),
    onSuccess: async access => {
      await client.cancelQueries({ queryKey: ['hub-access'] });
      client.setQueryData(['hub-access'], access);
    },
  });
  const [hubIngestToken, setHubIngestToken] = useState('');
  const [hubReadToken, setHubReadToken] = useState('');
  const [allowRemoteUpdate, setAllowRemoteUpdate] = useState(saved.roles?.allowRemoteUpdate ?? false);
  const [allowRemoteConfig, setAllowRemoteConfig] = useState(saved.roles?.allowRemoteConfig ?? false);
  const [hubUpdateToken, setHubUpdateToken] = useState('');
  const [upstreamUpdateToken, setUpstreamUpdateToken] = useState('');
  const [clearHubUpdateToken, setClearHubUpdateToken] = useState(false);
  const [clearUpstreamUpdateToken, setClearUpstreamUpdateToken] = useState(false);
  const [upstreamEnabled, setUpstreamEnabled] = useState(saved.roles?.upstreamEnabled ?? false);
  const [upstreamUrl, setUpstreamUrl] = useState(saved.roles?.upstreamUrl || saved.url);
  const [upstreamToken, setUpstreamToken] = useState('');
  const destinationChanged = hubURL(upstreamUrl) !== hubURL(saved.roles?.upstreamUrl || saved.url);
  const canReadUpstream = !!token.trim() || (saved.tokenSet && hubURL(upstreamUrl) === hubURL(saved.url));
  // A saved read-only session can keep displaying until the user changes its roles.
  const readOnly = saved.source === 'Hub' && !saved.roles?.upstreamEnabled && !upstreamEnabled &&
    !hubEnabled && !collectorEnabled && displayRequested;
  const upstreamDisplay = upstreamEnabled && canReadUpstream && (!hubEnabled || !preferLocal);
  const displayEnabled = displayRequested && (readOnly || upstreamDisplay || hubEnabled || (!upstreamEnabled && collectorEnabled));
  const source = displayEnabled && (readOnly || upstreamDisplay) ? 'Hub' : 'Local';
  const url = upstreamUrl;

  const [pending, setPending] = useState<DisplayChange>({});
  const [done, setDone] = useState(false);
  const [failed, setFailed] = useState<Scope | null>(null);

  const rolesDirty =
    collectorEnabled !== (saved.roles?.collectorEnabled ?? true) ||
    displayEnabled !== (saved.roles?.displayEnabled ?? true) ||
    nodeName !== (saved.roles?.nodeName ?? '') ||
    hubEnabled !== (saved.roles?.hubEnabled ?? false) ||
    hubName !== (saved.roles?.hubName ?? '') ||
    hubListen !== (saved.roles?.hubListen || '0.0.0.0:17321') ||
    profiles !== (saved.roles?.firewallProfiles ?? 2) ||
    hubIngestToken !== '' ||
    hubReadToken !== '' || hubUpdateToken !== '' || upstreamUpdateToken !== '' ||
    clearHubUpdateToken || clearUpstreamUpdateToken ||
    allowRemoteUpdate !== (saved.roles?.allowRemoteUpdate ?? false) ||
    allowRemoteConfig !== (saved.roles?.allowRemoteConfig ?? false) ||
    upstreamEnabled !== (saved.roles?.upstreamEnabled ?? false) ||
    (upstreamEnabled && (destinationChanged || upstreamToken !== '' || token !== ''));

  const connectionDirty = source !== (saved.source || 'Local') || rolesDirty ||
    (readOnly && (destinationChanged || token !== ''));
  useDraftDirty(connectionDirty);
  const edit = <T,>(set: (value: T) => void) => (value: T) => { set(value); setDone(false); };
  function changeRoles(collect: boolean, host: boolean) {
    setCollectorEnabled(collect);
    setHubEnabled(host);
    if (!collect && !host) {
      setUpstreamEnabled(false);
      setDisplayRequested(false);
    }
  }

  async function submitConnection() {
    setDone(false);
    setFailed(null);
    const roles: RolesSave | undefined = rolesDirty || upstreamEnabled ? {
      displayEnabled, hubName,
      collectorEnabled,
      collectLimits,
      nodeId,
      nodeName,
      hubEnabled,
      hubId,
      hubListen, firewallProfiles: profiles,
      hubIngestToken: hubEnabled ? hubIngestToken : '',
      hubReadToken: hubEnabled ? hubReadToken : '',
      upstreamEnabled,
      useDisplayHub: false,
      upstreamUrl,
      upstreamToken: upstreamEnabled ? upstreamToken : '',
      allowRemoteUpdate: (hubEnabled || upstreamEnabled || readOnly) && allowRemoteUpdate,
      allowRemoteConfig: (hubEnabled || upstreamEnabled || readOnly) && allowRemoteConfig,
      hubUpdateToken: hubEnabled ? hubUpdateToken : '',
      upstreamUpdateToken: upstreamEnabled || readOnly ? upstreamUpdateToken : '',
      clearHubUpdateToken, clearUpstreamUpdateToken,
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
      setPreferLocal(view.source === 'Local' && !!view.roles?.hubEnabled);
      setToken('');
      if (view.roles) {
        setCollectorEnabled(view.roles.collectorEnabled);
        setDisplayRequested(view.roles.displayEnabled);
        setNodeName(view.roles.nodeName);
        setHubEnabled(view.roles.hubEnabled);
        setHubName(view.roles.hubName);
        setHubListen(view.roles.hubListen);
        setAllowRemoteUpdate(view.roles.allowRemoteUpdate);
        setAllowRemoteConfig(view.roles.allowRemoteConfig);
        setUpstreamEnabled(view.roles.upstreamEnabled);
        setUpstreamUrl(view.roles.upstreamUrl || view.url);
      }
      setHubIngestToken('');
      setHubReadToken('');
      setHubUpdateToken('');
      setUpstreamUpdateToken('');
      setClearHubUpdateToken(false);
      setClearUpstreamUpdateToken(false);
      setUpstreamToken('');
      if (hubEnabled || saved.roles?.hubEnabled) firewall.mutate();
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
        screenProtection: change.screenProtection,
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

  const currentWidget: WidgetConfig = pending.widget ?? saved.widget ?? { enabled: false, view: 'limits' };
  const currentNotifications: NotificationConfig = pending.notifications ?? saved.notifications ?? {
    enabled: true, limitWarnPercent: 20, limitCriticalPercent: 5, notifyReset: true, soundEnabled: false, dailyCostLimitUsd: 0, nodeOfflineMinutes: 10,
  };

  return {
    saved, source, url, token, connectionDirty, done, displayOffHint: displayOffHint(saved),
    collectorEnabled, collectLimits, nodeId, nodeName,
    hubEnabled, hubId, hubListen, hubIngestToken, hubReadToken,
    upstreamEnabled, upstreamUrl, upstreamToken, destinationChanged, canReadUpstream, displayEnabled, hubName,
    sameHub: source === 'Hub' && upstreamEnabled,
    setCollectorEnabled: edit((value: boolean) => changeRoles(value, hubEnabled)),
    setNodeName: edit(setNodeName),
    setHubEnabled: edit((value: boolean) => changeRoles(collectorEnabled, value)),
    setHubName: edit(setHubName),
    setDisplayEnabled: edit(setDisplayRequested),
    setHubListen: edit(setHubListen),
    setHubIngestToken: edit(setHubIngestToken),
    setHubReadToken: edit(setHubReadToken),
    allowRemoteUpdate, setAllowRemoteUpdate: edit(setAllowRemoteUpdate),
    allowRemoteConfig, setAllowRemoteConfig: edit(setAllowRemoteConfig),
    hubUpdateToken, setHubUpdateToken: edit(setHubUpdateToken),
    upstreamUpdateToken, setUpstreamUpdateToken: edit(setUpstreamUpdateToken),
    clearHubUpdateToken, setClearHubUpdateToken: edit(setClearHubUpdateToken),
    clearUpstreamUpdateToken, setClearUpstreamUpdateToken: edit(setClearUpstreamUpdateToken),
    setUpstreamEnabled: edit(setUpstreamEnabled),
    setUpstreamUrl: edit((value: string) => {
      if (hubURL(value) !== hubURL(upstreamUrl)) {
        setUpstreamToken('');
        setUpstreamUpdateToken('');
        setAllowRemoteUpdate(false);
        setAllowRemoteConfig(false);
        setToken('');
      }
      setUpstreamUrl(value);
    }),
    connectHub: edit((info: { address: string; send: string; read?: string }) => {
      if (hubURL(info.address) !== hubURL(upstreamUrl)) {
        setUpstreamUpdateToken('');
        setAllowRemoteUpdate(false);
        setAllowRemoteConfig(false);
      }
      setUpstreamUrl(info.address);
      setUpstreamToken(info.send);
      setToken(info.read ?? '');
      setDisplayRequested(!!info.read || hubEnabled);
      setPreferLocal(!info.read);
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
    setSource: edit((value: string) => setPreferLocal(value === 'Local')),
    setToken: edit(setToken),
    setDisplay: (display: string) => void applyDisplay({ display }),
    setStyle: (style: string) => void applyDisplay({ style }),
    setCycle: (cycle: boolean) => void applyDisplay({ cycle }),
    setCycleSeconds: (cycleSeconds: number) => void applyDisplay({ cycleSeconds }),
    setServiceCycleSeconds: (serviceCycleSeconds: number) => void applyDisplay({ serviceCycleSeconds }),
    screenProtection: pending.screenProtection ?? saved.screenProtection,
    setScreenProtection: (screenProtection: boolean) => void applyDisplay({ screenProtection }),
    setAwayMinutes: (awayMinutes: number) => void applyDisplay({ awayMinutes }),
    setWidget: (change: Partial<WidgetConfig>) => applyDisplay({ widget: { ...currentWidget, ...change } }),
    setNotifications: (change: Partial<NotificationConfig>) => void applyDisplay({ notifications: { ...currentNotifications, ...change } }),
    setPresentation, setService,
    serviceLayout: saved.themes?.find(theme => theme.id === (pending.style ?? saved.limitStyle))?.dataLayout.startsWith('service-') ?? false,
    profiles, setProfiles: edit(setProfiles), firewall,
    saving: save.isPending || firewall.isPending,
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
