import { queryOptions, useMutation, useQueryClient } from '@tanstack/react-query';
import * as Settings from '@bindings/token-monitor-turzx/internal/settings/service';
import type { SaveRequest } from '@bindings/token-monitor-turzx/internal/settings/models';
import { getWidget } from '../analytics/queries';

export function useSetWidgetLimitsShown() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ keys, shown }: { keys: string[]; shown: boolean }) => Settings.SetWidgetLimitsShown(keys, shown),
    onSuccess: async () => {
      const filter = { queryKey: getWidget().queryKey };
      await client.cancelQueries(filter);
      await client.invalidateQueries(filter);
    },
  });
}

export const { HubAccess: getHubAccess, TestConnection: testConnection } = Settings;
export const settingsKey = ['settings'] as const;
export function copyConnectionString(local: boolean, address: string, display: boolean) {
  return Settings.CopyConnectionString(local, address, display);
}
export const getSettings = () => queryOptions({ queryKey: settingsKey, queryFn: () => Settings.Get() });
export function useSaveSettings() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (request: SaveRequest) => Settings.Save(request),
    onMutate: () => client.cancelQueries({ queryKey: settingsKey }),
    onSuccess: (view) => { client.setQueryData(settingsKey, view); void client.invalidateQueries({ queryKey: ['display', 'services'] }); },
  });
}
