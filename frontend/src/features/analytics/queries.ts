import { useEffect } from 'react';
import { focusManager, queryOptions, replaceEqualDeep, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Events } from '@wailsio/runtime';
import * as Analytics from '@bindings/token-monitor-turzx/internal/analytics/service';
import type { Dashboard } from '@bindings/token-monitor-turzx/internal/analytics/models';

export const analyticsKey = ['analytics'] as const;

export function useConnection(generation: number, enabled: boolean) {
  const client = useQueryClient();
  useEffect(() => {
    if (!enabled) return;
    const filter = { queryKey: ['connection', generation] };
    // A reading and its connection status often arrive in the same frame.
    let frame = 0;
    const refresh = () => {
      if (frame || !focusManager.isFocused()) return;
      frame = requestAnimationFrame(() => {
        frame = 0;
        // An initial request in progress can predate the event, even with no cached data.
        void client.cancelQueries(filter);
        void client.invalidateQueries(filter);
      });
    };
    const offUsage = Events.On('usage:changed', refresh);
    const offLink = Events.On('connection:changed', refresh);
    return () => { cancelAnimationFrame(frame); offUsage(); offLink(); };
  }, [client, enabled, generation]);
  return useQuery({
    queryKey: ['connection', generation],
    queryFn: () => Analytics.GetConnection(),
    enabled,
    refetchOnWindowFocus: true,
  });
}

export const getDashboard = () =>
  queryOptions({
    queryKey: [...analyticsKey, 'dashboard'],
    queryFn: async ({ client, queryKey }) => {
      const previous = client.getQueryData<Dashboard>(queryKey);
      const version = previous?.history && previous.historyVersion;
      const { historyPatch, ...next } = await Analytics.GetDashboard(version || '');
      if (historyPatch && previous?.history?.rows) {
        // Apply the patch to the exact snapshot used for this call, even if
        // another refetch finished in the meantime. Keep old snapshots intact.
        const { start, remove, rows } = historyPatch;
        const before = previous.history.rows;
        if (rows?.length === remove) {
          // Most updates replace just today's totals. Copy the outer array once.
          const updated = remove ? before.slice() : before;
          for (let i = 0; i < remove; i++) updated[start + i] = rows[i];
          next.history = remove ? { ...previous.history, rows: updated } : previous.history;
        } else {
          next.history = { ...previous.history, rows: before.slice(0, start).concat(rows ?? [], before.slice(start + remove)) };
        }
      } else if (version && next.historyVersion === version) {
        next.history = previous.history;
      }
      return next;
    },
    // Unchanged rows already share references. Avoid deep-comparing every
    // number in a newly received table, but still reuse equal polling results.
    structuralSharing: (old, next) => (old as Dashboard | undefined)?.history === (next as Dashboard).history
      ? replaceEqualDeep(old, next) : next,
    refetchInterval: 5_000,
  });

export const getWidget = () =>
  queryOptions({
    queryKey: [...analyticsKey, 'widget'],
    queryFn: () => Analytics.GetWidget(),
    refetchInterval: 5_000,
  });

export const getAnalytics = () =>
  queryOptions({
    queryKey: analyticsKey,
    queryFn: () => Analytics.Get(),
    refetchInterval: 5_000,
  });

export function useClearNotifications() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: () => Analytics.ClearNotifications(),
    onSuccess: () => void client.invalidateQueries({ queryKey: analyticsKey, exact: true }),
  });
}

export const subscribeUsage = (onChange: () => void) => Events.On('usage:changed', () => {
  if (focusManager.isFocused()) onChange();
});

export function subscribeAnalytics(onChange: () => void) {
  const offUsage = subscribeUsage(onChange);
  const offNotif = Events.On('notifications:changed', () => { if (focusManager.isFocused()) onChange(); });
  return () => {
    offUsage();
    offNotif();
  };
}
