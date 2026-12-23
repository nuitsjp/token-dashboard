import { useEffect } from 'react';
import { Events } from '@wailsio/runtime';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import * as Fleet from '@bindings/token-monitor-turzx/internal/fleet/service';
import type { RemoteConfigSave } from '@bindings/token-monitor-turzx/internal/fleet/models';

export const remoteConfigStatusKey = ['remote-config', 'status'] as const;
export const remoteConfigDeviceKey = (targetId: string) =>
  ['remote-config', 'device', targetId] as const;

export const copyRemoteConnectionString = Fleet.CopyRemoteConnectionString;
export const testRemoteConnection = Fleet.TestRemoteConnection;

export function useRemoteConfigStatus(enabled: boolean) {
  const client = useQueryClient();
  useEffect(() => {
    if (!enabled) return;
    const refresh = () => void client.invalidateQueries({ queryKey: ['remote-config'] });
    const offFleet = Events.On('fleet:changed', refresh);
    const offConnection = Events.On('connection:changed', refresh);
    return () => { offFleet(); offConnection(); };
  }, [client, enabled]);
  return useQuery({
    queryKey: remoteConfigStatusKey,
    queryFn: () => Fleet.RemoteConfigStatus(),
    enabled,
    refetchInterval: 4_000,
  });
}

export function useRemoteConfig(targetId: string | undefined, instance: string | undefined, enabled: boolean) {
  return useQuery({
    queryKey: remoteConfigDeviceKey(targetId ?? ''),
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
    onSuccess: async view => {
      const key = remoteConfigDeviceKey(view.targetId);
      await client.cancelQueries({ queryKey: key });
      client.setQueryData(key, view);
      void client.invalidateQueries({ queryKey: remoteConfigStatusKey });
      void client.invalidateQueries({ queryKey: ['connection'] });
    },
  });
}
