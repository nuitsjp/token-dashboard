import { queryOptions, useMutation, useQueryClient } from '@tanstack/react-query';
import { Application as RuntimeApplication, Events } from '@wailsio/runtime';
import * as Application from '@bindings/token-monitor-turzx/internal/desktop/service';
export const appInfo = () => queryOptions({ queryKey: ['app', 'info'], queryFn: () => Application.GetInfo(), staleTime: Infinity });
const backgroundKey = ['app', 'background'] as const;
export const backgroundState = () => queryOptions({
  queryKey: backgroundKey,
  queryFn: () => Application.GetBackground(),
  refetchInterval: query => query.state.data?.mode ? 3_000 : false,
});
export function useSwitchBackground() {
  const client = useQueryClient();
  return useMutation({
    mutationKey: backgroundKey,
    mutationFn: (mode: string) => Application.SwitchBackground(mode),
    onMutate: () => client.cancelQueries({ queryKey: backgroundKey }),
    onSuccess: state => client.setQueryData(backgroundKey, state),
    onError: () => client.invalidateQueries({ queryKey: backgroundKey }),
  });
}
export const ready = () => Application.Ready();
export async function confirmQuit() {
  await Application.ConfirmQuit();
  await RuntimeApplication.Quit();
}
export const subscribeClose = (handler: () => void) => Events.On('app:close-requested', handler);
export function reportFrontendError(error: unknown) {
  const message = error instanceof Error ? `${error.name}: ${error.message}` : 'Unhandled frontend error';
  void Application.ReportFrontendError(message.slice(0, 2000)).catch(() => console.error('診断情報をGoへ送信できませんでした。'));
}
