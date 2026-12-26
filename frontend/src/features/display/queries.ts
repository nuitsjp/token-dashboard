import { focusManager, queryOptions, useMutation, useQueryClient } from '@tanstack/react-query';
import { getWidget } from '../analytics/queries';
import { Events } from '@wailsio/runtime';
import * as Display from '@bindings/token-monitor-turzx/internal/display/service';

export const previewKey = ['display', 'preview'] as const;
export const getPreview = () => queryOptions({ queryKey: previewKey, gcTime: 0, queryFn: () => Display.Preview() });
export const stylePreview = (id: string) => Display.StylePreview(id);
export const subscribePreview = (handler: () => void) => Events.On('display:updated', () => {
  if (focusManager.isFocused()) handler();
});
export const servicesKey = ['display', 'services'] as const;
export const getServices = () => queryOptions({ queryKey: servicesKey, queryFn: () => Display.Services() });

export const limitsKey = ['display', 'limits'] as const;
export const getLimits = () => queryOptions({ queryKey: limitsKey, queryFn: () => Display.Limits() });
export function useSetShown() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ keys, shown }: { keys: string[]; shown: boolean }) => Display.SetShown(keys, shown),
    onSuccess: async (contracts) => {
      await client.cancelQueries({ queryKey: limitsKey });
      client.setQueryData(limitsKey, contracts);
      await client.invalidateQueries({ queryKey: getWidget().queryKey });
    },
  });
}
