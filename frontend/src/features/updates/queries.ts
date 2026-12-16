import { useEffect } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Application as RuntimeApplication, Events } from '@wailsio/runtime';
import * as Updates from '@bindings/token-monitor-turzx/internal/updates/service';
import { overview, start } from './network';
const preview = import.meta.env.VITE_REVIEW_UPDATES === '1';
const key = ['updates', 'status'] as const;
export function useUpdates() {
  const client = useQueryClient();
  const status = useQuery({ queryKey: key, queryFn: () => Updates.GetStatus() });
  useEffect(() => Events.On('updates:progress', ({ data }) => {
    if (data && typeof data.phase === 'string') client.setQueryData(key, data);
  }), [client]);
  const apply = useMutation({ mutationKey: ['updates'], mutationFn: async () => {
    if (preview) return;
    await Updates.Apply();
    await RuntimeApplication.Quit();
  } });
  const network = useQuery({ queryKey: ['updates', 'network'], queryFn: overview, enabled: preview, refetchInterval: 1500 });
  const begin = useMutation({ mutationKey: ['updates'], mutationFn: start,
    onSuccess: () => client.invalidateQueries({ queryKey: ['updates', 'network'] }) });
  if (preview) return { status: { data: { phase: 'ready', version: '2.0.0', available: true } }, apply, network, begin };
  return { status, apply, network, begin };
}
