import { useEffect } from 'react';
import { useIsMutating, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Application as RuntimeApplication, Events } from '@wailsio/runtime';
import * as Updates from '@bindings/token-monitor-turzx/internal/updates/service';
import * as Fleet from '@bindings/token-monitor-turzx/internal/fleet/service';
const key = ['updates', 'status'] as const;
export function useNetworkUpdates() {
  return useQuery({ queryKey: ['updates', 'network'], queryFn: () => Fleet.Overview(),
    refetchInterval: query => query.state.data?.job?.running ? 1000 : 4000 });
}

export function useDeviceUpdate() {
  const client = useQueryClient();
  const busy = useIsMutating({ mutationKey: ['updates'] }) > 0;
  const network = useNetworkUpdates();
  const start = useMutation({ mutationKey: ['updates', 'device'],
    mutationFn: ({ plan, id, version }: { plan: string; id: string; version: string }) =>
      Fleet.StartDevice(plan, id, version),
    onSuccess: () => client.invalidateQueries({ queryKey: ['updates', 'network'] }) });
  return { network, start, busy };
}

export function useUpdates() {
  const client = useQueryClient();
  const status = useQuery({ queryKey: key, queryFn: () => Updates.GetStatus() });
  useEffect(() => Events.On('updates:progress', ({ data }) => {
    if (data && typeof data.phase === 'string') client.setQueryData(key, data);
  }), [client]);
  const apply = useMutation({ mutationKey: ['updates'], mutationFn: async () => {
    await Updates.Apply();
    await RuntimeApplication.Quit();
  } });
  const network = useNetworkUpdates();
  const startingDevice = useIsMutating({ mutationKey: ['updates', 'device'] }) > 0;
  const begin = useMutation({ mutationKey: ['updates'], mutationFn: (plan: string) => Fleet.Start(plan),
    onSuccess: () => client.invalidateQueries({ queryKey: ['updates', 'network'] }) });
  return { status, apply, network, begin, startingDevice };
}

// Runs the same check and download as the background loop; a ready installer appears in the Updates card.
export function useCheckUpdates() {
  const client = useQueryClient();
  return useMutation({ mutationKey: ['updates', 'check'], mutationFn: async () => {
    let status = await Updates.Check();
    if (status.available && status.phase !== 'ready') status = await Updates.Download();
    return status;
  }, onSettled: () => client.invalidateQueries({ queryKey: key }) });
}
