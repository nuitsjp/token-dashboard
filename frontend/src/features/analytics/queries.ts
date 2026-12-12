import { queryOptions, useMutation, useQueryClient } from '@tanstack/react-query';
import { Events } from '@wailsio/runtime';
import * as Analytics from '@bindings/token-monitor-turzx/internal/analytics/service';

export const analyticsKey = ['analytics'] as const;

export const getConnection = (generation: number) =>
  queryOptions({
    queryKey: [...analyticsKey, 'connection', generation],
    queryFn: () => Analytics.GetConnection(),
    refetchInterval: 2_000,
  });

export const getDashboard = (hub: string, device: string) =>
  queryOptions({
    queryKey: [...analyticsKey, 'dashboard', hub, device],
    queryFn: () => Analytics.GetDashboard(hub, device),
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
