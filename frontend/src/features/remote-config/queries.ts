import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import * as Fleet from '@bindings/token-monitor-turzx/internal/fleet/service';
import type { RemoteConfigSave } from '@bindings/token-monitor-turzx/internal/fleet/models';

export const remoteConfigStatusKey = ['remote-config', 'status'] as const;
export const remoteConfigDeviceKey = (targetId: string, instance: string) =>
  ['remote-config', 'device', targetId, instance] as const;

export function useRemoteConfigStatus(enabled: boolean) {
  return useQuery({
    queryKey: remoteConfigStatusKey,
    queryFn: () => Fleet.RemoteConfigStatus(),
    enabled,
    refetchInterval: 4_000,
  });
}

export function useRemoteConfig(targetId: string | undefined, instance: string | undefined, enabled: boolean) {
  return useQuery({
    queryKey: remoteConfigDeviceKey(targetId ?? '', instance ?? ''),
    queryFn: () => Fleet.GetRemoteConfig(targetId!, instance ?? ''),
    enabled: enabled && !!targetId,
    retry: false,
    refetchOnWindowFocus: false,
  });
}

export function useSaveRemoteConfig() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (request: RemoteConfigSave) => Fleet.SaveRemoteConfig(request),
    onSuccess: view => {
      client.setQueryData(remoteConfigDeviceKey(view.targetId, view.instance), view);
      void client.invalidateQueries({ queryKey: remoteConfigStatusKey });
      void client.invalidateQueries({ queryKey: ['connection'] });
    },
  });
}
