import { createContext, useContext, useState, type ReactNode } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { NotificationConfig, RolesSave, View, WidgetConfig } from '@bindings/token-monitor-turzx/internal/settings/models';
import type { Presentation, ServiceContent } from '@bindings/token-monitor-turzx/internal/display/models';
import { getHubAccess, getSettings, useSaveSettings } from '../../features/settings/queries';
import { ErrorNotice } from '../../shared/ErrorNotice';
import { publicError } from '../../shared/errors';
import type { RemoteConfigSave, RemoteConfigView } from '@bindings/token-monitor-turzx/internal/fleet/models';

type Scope = 'display' | 'service-interval';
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

function displayOffHint(saved: View) {
  const roles = saved.roles;
  if (!roles || roles.displayEnabled) return;
  if (!roles.collectorEnabled && !roles.hubEnabled) {
    return 'In Connection → This PC, enable Collector or Hub, then turn on Display.';
  }
  if (!roles.hubEnabled && roles.upstreamEnabled &&
    (!saved.tokenSet || hubURL(roles.upstreamUrl) !== hubURL(saved.url))) {
    return 'In Connection → This PC, add a read token and turn on Display.';
  }
  return 'In Connection → This PC, turn on Display.';
}

function useDraft(saved: View) {
  const save = useSaveSettings();
  const r = saved.roles;
  const upstreamUrl = r?.upstreamUrl || saved.url || '';
  const local: RemoteConfigView = {
    kind: 'desktop', targetId: 'pc', instance: '',
    nodeId: r?.nodeId, hubId: r?.hubId, nodeName: r?.nodeName ?? '',
    collectorEnabled: r?.collectorEnabled ?? true, collectLimits: r?.collectLimits ?? true,
    hubEnabled: !!r?.hubEnabled, hubListen: r?.hubListen || '0.0.0.0:17321', hubName: r?.hubName,
    hubIngestTokenSet: r?.hubIngestTokenSet, hubReadTokenSet: r?.hubReadTokenSet,
    upstreamEnabled: !!r?.upstreamEnabled, upstreamUrl, upstreamTokenSet: r?.upstreamTokenSet,
    upstreamReadSet: saved.tokenSet && hubURL(upstreamUrl) === hubURL(saved.url),
    displayEnabled: r?.displayEnabled ?? true, displaySource: saved.source,
  };
  const profiles = r?.firewallProfiles ?? 2;
  const client = useQueryClient();
  const firewall = useMutation({
    mutationFn: () => getHubAccess(true),
    onSuccess: async access => {
      await client.cancelQueries({ queryKey: ['hub-access'] });
      client.setQueryData(['hub-access'], access);
    },
  });
  const [pending, setPending] = useState<DisplayChange>({});
  const [failed, setFailed] = useState<Scope | null>(null);

  async function saveConnection(next: RemoteConfigSave, firewallProfiles = profiles) {
    const roles: RolesSave = {
      nodeId: r?.nodeId ?? '', nodeName: next.nodeName,
      collectorEnabled: next.collectorEnabled, collectLimits: next.collectLimits,
      hubEnabled: next.hubEnabled, hubId: r?.hubId ?? '', hubName: next.hubName ?? '',
      hubListen: next.hubListen ?? '', hubIngestToken: next.hubIngestToken ?? '',
      hubReadToken: next.hubReadToken ?? '', firewallProfiles,
      upstreamEnabled: !!next.upstreamEnabled, upstreamUrl: next.upstreamUrl ?? '',
      upstreamToken: next.upstreamToken ?? '', useDisplayHub: false, displayEnabled: !!next.displayEnabled,
    };
    setFailed(null);
    await save.mutateAsync({
      source: next.displaySource || 'Local', url: roles.upstreamUrl, token: next.upstreamReadToken ?? '',
      displayID: saved.displayID, limitStyle: saved.limitStyle,
      cycle: saved.cycle, cycleSeconds: saved.cycleSeconds,
      serviceCycleSeconds: saved.serviceCycleSeconds, awayMinutes: saved.awayMinutes,
      presentation: saved.presentation, roles,
    });
    if (roles.hubEnabled !== local.hubEnabled || (roles.hubEnabled &&
      (roles.hubListen !== local.hubListen || profiles !== firewallProfiles))) firewall.mutate();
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
    saved, local, saveConnection, profiles, firewall, displayOffHint: displayOffHint(saved),
    display: pending.display ?? (saved.displayID || automatic),
    style: pending.style ?? (saved.limitStyle || 'Gauges'),
    cycle: pending.cycle ?? saved.cycle,
    cycleSeconds: saved.cycleSeconds,
    serviceCycleSeconds: saved.serviceCycleSeconds,
    awayMinutes: saved.awayMinutes,
    widget: currentWidget,
    notifications: currentNotifications,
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
    saving: save.isPending || firewall.isPending,
    errorFor: (scope: Scope) => failed === scope ? save.error : null,
    fields: save.error ? publicError(save.error).fieldErrors ?? {} : {},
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
