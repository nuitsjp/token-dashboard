import { useEffect } from 'react';
import { queryOptions, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Events } from '@wailsio/runtime';
import * as Analytics from '@bindings/token-monitor-turzx/internal/analytics/service';

export const analyticsKey = ['analytics'] as const;

export function useConnection(generation: number, enabled: boolean) {
  const client = useQueryClient();
  useEffect(() => {
    if (!enabled) return;
    const filter = { queryKey: ['connection', generation] };
    // A reading and its connection status often arrive in the same frame.
    let frame = 0;
    const refresh = () => {
      if (frame) return;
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

export const getDashboard = (hub: string, device: string) =>
  queryOptions({
    queryKey: [...analyticsKey, 'dashboard', hub, device],
    queryFn: () => Analytics.GetDashboard(hub, device),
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
    onSuccess: () => void client.invalidateQueries({ queryKey: analyticsKey }),
  });
}

export function subscribeAnalytics(onChange: () => void) {
  const offUsage = Events.On('usage:changed', onChange);
  const offNotif = Events.On('notifications:changed', onChange);
  return () => {
    offUsage();
    offNotif();
  };
}
