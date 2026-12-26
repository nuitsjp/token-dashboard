import { useCallback, useEffect, useState } from 'react';
import { Link, Outlet, useNavigate, useRouterState } from '@tanstack/react-router';
import { Events, Window } from '@wailsio/runtime';
import { focusManager, useIsMutating, useQuery, useQueryClient } from '@tanstack/react-query';
import { Alert, Button, Group, Modal, NavLink, Stack, Text } from '@mantine/core';
import { appInfo, confirmQuit, ready, subscribeClose } from '../features/application/queries';
import { ErrorNotice } from '../shared/ErrorNotice';
import { ExitProvider, useExit } from '../shared/ExitContext';
import { SettingsDraftProvider, useSettingsDraft } from '../usecases/configure-hub/SettingsDraft';
import { useUpdates } from '../features/updates/queries';
import { UpdateFooter, MockUpdateFooter } from '../usecases/update-app/UpdateFooter';
import { UpdateApp } from '../usecases/update-app/UpdateApp';
import { DesktopWidget } from '../usecases/desktop-widget/DesktopWidget';
import { getWidget } from '../features/analytics/queries';
import { getSettings } from '../features/settings/queries';
import styles from './Shell.module.css';

const icon = (path: string) => <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden><path d={path} /></svg>;

function Content() {
  const pathname = useRouterState({ select: s => s.location.pathname });
  const system = ['/connection', '/notifications', '/general'].includes(pathname);
  const info = useQuery(appInfo());
  const navigate = useNavigate();
  const draft = useSettingsDraft();
  const main = pathname !== '/widget' && pathname !== '/popover';
  useEffect(() => {
    if (!main) return;
    return Events.On('main:navigate', ({ data }) => {
      if (data === '/dashboard' || data === '/desktop-widget') void navigate({ to: data });
    });
  }, [main, navigate]);
  const updates = useUpdates(main && !!info.data && !info.data.uiMock);
  const { dirty } = useExit();
  const busy = useIsMutating() > 0;
  const [closing, setClosing] = useState(false);
  const [error, setError] = useState<unknown>(null);
  useEffect(() => {
    const off = subscribeClose(() => setClosing(true));
    void ready().catch(setError);
    return off;
  }, []);
  // The window grows out of the widget once the page is drawn, and the content
  // fades in on the way. Collapsing hides the page and shows it again later.
  const client = useQueryClient();
  const [motion, setMotion] = useState<'waiting' | 'opening' | 'collapsing'>('waiting');
  const drawn = useCallback(() => {
    requestAnimationFrame(() => requestAnimationFrame(() => {
      setMotion('opening');
      void Events.Emit('main:painted', null);
    }));
  }, []);
  useEffect(() => {
    if (!main) return;
    // WebView2 can still report a visible document after native Hide().
    // Suspend polling until the window is expanded, then use browser visibility again.
    const off = Events.On('main:collapsed', ({ data }) => focusManager.setFocused(data ? false : undefined));
    let visible = focusManager.isFocused();
    const unsubscribe = focusManager.subscribe(focused => {
      if (visible === focused) return;
      visible = focused;
      if (!focused) { setMotion('waiting'); return; }
      // No change is sent to a collapsed page.
      const widget = Promise.all([getSettings().queryKey, getWidget().queryKey].map(queryKey => client.invalidateQueries({ queryKey })));
      void widget.then(drawn);
      void client.invalidateQueries({}, { cancelRefetch: false });
    });
    return () => { off(); unsubscribe(); focusManager.setFocused(undefined); };
  }, [main, client, drawn]);
  function collapse() {
    setMotion('collapsing');
    void Events.Emit('main:collapse', { route: pathname, unsaved: dirty });
    // Still visible after this time means that it could not be collapsed.
    window.setTimeout(() => setMotion(now => now === 'collapsing' ? 'opening' : now), 2000);
  }
  if (!main) {
    return <Outlet />;
  }
  async function close() { try { await confirmQuit(); } catch (failure) { setError(failure); } }
  const desktop = !!info.data && !info.data.server;
  const widget = desktop ? draft?.widget : undefined;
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
    <div className={styles.body}>
    <div className={styles.workspace} data-motion={widget ? motion : undefined}><div className={styles.frame}>
      <nav className={styles.side} aria-label="Menu">
        <span className={styles.group}>Monitor</span>
        <NavLink component={Link} to="/dashboard" label="Dashboard" leftSection={icon('M3 3v18h18M8 16v-4m5 4V6m5 10V9')} />
        <span className={styles.group}>Display</span>
        <NavLink component={Link} to="/" label="USB Display" leftSection={icon('M3 4h18v12H3zM8 20h8M12 16v4')} activeOptions={{ exact: true }} />
        <NavLink component={Link} to="/desktop-widget" label="Desktop Widget" leftSection={icon('M3 4h18v16H3zM3 9h18M10 9v11')} />
        <NavLink component={Link} to="/usage-limits" label="Usage Limits" leftSection={icon('M3 5h18v5H3zM3 14h18v5H3zM15 5v5M9 14v5')} />
        <span className={styles.group}>System</span>
        <NavLink component={Link} to="/connection" label="Connection" leftSection={icon('M3 4h18v6H3zM3 14h18v6H3zM7 7h.01M7 17h.01')} />
        <NavLink component={Link} to="/notifications" label="Notifications" leftSection={icon('M4 17h16l-2-4V9a6 6 0 0 0-12 0v4zM10 20q2 3 4 0')} />
        <NavLink component={Link} to="/general" label="General" leftSection={icon('M4 6h10M18 6h2M4 12h4M12 12h8M4 18h12M20 18h0M14 4v4M10 10v4M16 16v4')} />
        {info.data && (info.data.uiMock
          ? <MockUpdateFooter version={info.data.version} />
          : <UpdateFooter version={info.data.version} updates={updates} desktop={desktop} />)}
      </nav>
      <main className={styles.main} data-system={system || undefined}>
        <Stack gap="md" className={styles.page}>
          {info.data && !info.data.uiMock && <UpdateApp updates={updates} />}
          <ErrorNotice error={info.error || error} />
          {info.data && !info.data.diagnosticsAvailable && <Alert color="yellow">Diagnostic logs cannot be saved. Check the access rights and free space of the data folder.</Alert>}
          <div className={styles.content} key={pathname}><Outlet /></div>
        </Stack>
      </main>
    </div></div>
    {widget && <aside className={styles.widget} style={{ width: widget.width || 296 }}><DesktopWidget onCollapse={collapse} onDrawn={drawn} /></aside>}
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
