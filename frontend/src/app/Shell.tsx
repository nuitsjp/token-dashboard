import { useEffect, useState } from 'react';
import { Link, Outlet, useNavigate, useRouterState } from '@tanstack/react-router';
import { Events, Window } from '@wailsio/runtime';
import { useIsMutating, useQuery } from '@tanstack/react-query';
import { Alert, Button, Group, Modal, NavLink, Stack, Text } from '@mantine/core';
import { appInfo, confirmQuit, ready, subscribeClose } from '../features/application/queries';
import { ErrorNotice } from '../shared/ErrorNotice';
import { ExitProvider, useExit } from '../shared/ExitContext';
import { SettingsDraftProvider, useSettingsDraft } from '../usecases/configure-hub/SettingsDraft';
import { UpdateApp } from '../usecases/update-app/UpdateApp';
import styles from './Shell.module.css';

const icon = (path: string) => <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden><path d={path} /></svg>;

function MiniMode() {
  const draft = useSettingsDraft();
  const enabled = !!draft?.widget.enabled;
  return <button className={styles.mini} type="button" aria-pressed={enabled}
    disabled={!draft || draft.saving} onClick={() => draft?.setWidget({ enabled: !enabled })}>
    {icon('M3 4h18v16H3zM11 11h7v6h-7z')} Mini mode
    <span aria-hidden className={styles.toggle} />
  </button>;
}

function Content() {
  const pathname = useRouterState({ select: s => s.location.pathname });
  const info = useQuery(appInfo());
  const navigate = useNavigate();
  const draft = useSettingsDraft();
  const main = pathname !== '/widget' && pathname !== '/popover';
  useEffect(() => {
    if (!main) return;
    return Events.On('main:navigate', ({ data }) => {
      if (data === '/dashboard' || data === '/settings') void navigate({ to: data });
    });
  }, [main, navigate]);
  const { dirty } = useExit();
  const busy = useIsMutating() > 0;
  const [closing, setClosing] = useState(false);
  const [error, setError] = useState<unknown>(null);
  useEffect(() => {
    const off = subscribeClose(() => setClosing(true));
    void ready().catch(setError);
    return off;
  }, []);
  if (!main) {
    return <Outlet />;
  }
  async function close() { try { await confirmQuit(); } catch (failure) { setError(failure); } }
  async function switchToWidget() {
    if (!draft) return;
    if (!draft.widget.enabled && !await draft.setWidget({ enabled: true })) return;
    await Window.Minimise();
  }
  const desktop = info.data && !info.data.server;
  return <div className={styles.shell}>
    <header className={styles.titlebar} style={{ ['--wails-draggable' as string]: 'drag' }}
      onDoubleClick={e => { if (desktop && e.target === e.currentTarget) void Window.ToggleMaximise(); }}>
      <div className={styles.brand}>
        <svg width="22" height="22" viewBox="0 0 28 28" fill="none" aria-hidden>
          <rect width="28" height="28" rx="8" fill="var(--dashboard-brand)" />
          <path d="M7 18v-5m7 8V7m7 9v-6" stroke="#112922" strokeWidth="3.5" strokeLinecap="round" />
        </svg>
        <span>Token Dashboard</span>
      </div>
      {desktop && <div className={styles.controls}>
        <button type="button" className={styles.shrink}
          title="Switch to mini mode" aria-label="Switch to mini mode" disabled={!draft || busy}
          onClick={() => void switchToWidget().catch(setError)}>
          {icon('M18 6 6 18M17 18H6V7')}
        </button>
        <button type="button" className={styles.caption} title="Minimize" aria-label="Minimize" onClick={() => void Window.Minimise()}>
          <svg width="10" height="10" viewBox="0 0 10 10" aria-hidden><path d="M0 5h10" stroke="currentColor" /></svg>
        </button>
        <button type="button" className={styles.caption} title="Maximize" aria-label="Maximize" onClick={() => void Window.ToggleMaximise()}>
          <svg width="10" height="10" viewBox="0 0 10 10" fill="none" aria-hidden><rect x=".5" y=".5" width="9" height="9" stroke="currentColor" /></svg>
        </button>
        <button type="button" className={`${styles.caption} ${styles.close}`} title="Close" aria-label="Close" onClick={() => void Window.Close()}>
          <svg width="10" height="10" viewBox="0 0 10 10" aria-hidden><path d="M0 0l10 10M10 0 0 10" stroke="currentColor" /></svg>
        </button>
      </div>}
    </header>
    <div className={styles.frame}>
      <nav className={styles.side} aria-label="Menu">
        <span className={styles.group}>Monitor</span>
        <NavLink component={Link} to="/dashboard" label="Dashboard" leftSection={icon('M3 3v18h18M8 16v-4m5 4V6m5 10V9')} />
        <NavLink component={Link} to="/" label="Display" leftSection={icon('M3 4h18v12H3zM8 20h8M12 16v4')} activeOptions={{ exact: true }} />
        <MiniMode />
        <span className={styles.group}>Manage</span>
        <NavLink component={Link} to="/styles" label="Styles" leftSection={icon('M4 4h7v7H4zM13 4h7v7h-7zM4 13h7v7H4zM13 13h7v7h-7z')} />
        <NavLink component={Link} to="/connection" label="Connection" leftSection={icon('M3 4h18v6H3zM3 14h18v6H3zM7 7h.01M7 17h.01')} />
        <NavLink component={Link} to="/settings" label="Settings" leftSection={icon('M4 6h10M18 6h2M4 12h4M12 12h8M4 18h12M20 18h0M14 4v4M10 10v4M16 16v4')} />
        <Text size="xs" c="dimmed" className={styles.version}>{info.data ? `Version ${info.data.version}` : ''}</Text>
      </nav>
      <main className={styles.main}>
        <Stack gap="md" className={styles.page}>
          <UpdateApp />
          <ErrorNotice error={info.error || error} />
          {info.data && !info.data.diagnosticsAvailable && <Alert color="yellow">Diagnostic logs cannot be saved. Check the access rights and free space of the data folder.</Alert>}
          <div className={styles.content} key={pathname}><Outlet /></div>
        </Stack>
      </main>
    </div>
    <Modal opened={closing} onClose={() => setClosing(false)} title="Exit the application?" centered>
      <Stack>
        <Text>{busy ? 'An operation is in progress. Wait for it to finish before exiting.' : dirty ? 'Unsaved changes will be discarded.' : 'The application will exit.'}</Text>
        <ErrorNotice error={error} />
        <Group justify="flex-end"><Button variant="default" onClick={() => setClosing(false)}>Back</Button><Button disabled={busy} onClick={() => void close()}>Exit</Button></Group>
      </Stack>
    </Modal>
  </div>;
}
export function Shell() {
  return <ExitProvider><SettingsDraftProvider><Content /></SettingsDraftProvider></ExitProvider>;
}
