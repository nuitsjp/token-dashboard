import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { MantineProvider } from '@mantine/core';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { DesktopWidget, normalizeWidgetView } from '../../src/usecases/desktop-widget/DesktopWidget';

const mocks = vi.hoisted(() => {
  const settings = {
    widget: { enabled: true, mode: 'compact', view: 'usage' },
    displayOffHint: undefined as string | undefined,
  };
  const draft = {
    widget: settings.widget,
    setWidget: vi.fn((change: Partial<typeof settings.widget>) => {
      draft.widget = { ...draft.widget, ...change };
      settings.widget = draft.widget;
    }),
  };
  const analytics = {
    plans: [{
      provider: 'Claude with a deliberately long provider name', plan: 'Max',
      windows: [{ id: 'session', label: 'Long session window', remainingPercent: 68, percentText: '68%', tone: 'warning', resetText: '4h 55m' }],
    }],
    nodes: [
      {
        nodeId: 'workstation-a', nodeName: 'A workstation with a long display name', timezone: 'Asia/Tokyo', via: null,
        updatedAt: '2026-12-12T00:00:00Z', lastSeenAt: '2026-12-12T00:00:00Z', status: 'online',
        todayTokens: 64_000, todayCostUsd: 0.95, monthTokens: 320_000, monthCostUsd: 8.5, allTimeTokens: 900_000, allTimeCostUsd: 24,
      },
      {
        nodeId: 'laptop-b', nodeName: 'Laptop B', timezone: 'Asia/Tokyo', via: ['hub'],
        updatedAt: '2026-12-12T00:00:00Z', lastSeenAt: '2026-12-11T23:55:00Z', status: 'offline',
        todayTokens: 1_000, todayCostUsd: 0.02, monthTokens: 4_000, monthCostUsd: 0.1, allTimeTokens: 8_000, allTimeCostUsd: 0.2,
      },
    ],
    daily: [
      { date: '2026-12-10', tokens: { input: 1, output: 2, cacheRead: 3, cacheWrite: 4, reasoning: 0 }, costUsd: 0.1 },
      { date: '2026-12-11', tokens: { input: 3, output: 4, cacheRead: 5, cacheWrite: 6, reasoning: 0 }, costUsd: 0.2 },
    ],
    burnRate: { tokensPerMin: 240, costUsdPerHour: 0.18 },
    tray: {
      ready: true, todayTokens: 64_000, todayCostUsd: 0.95, monthTokens: 320_000, monthCostUsd: 8.5,
      worstLimitLabel: 'Long session window', worstLimitRemaining: 68, severity: 'ok', onlineNodes: 1, totalNodes: 2, tooltip: 'ok',
    },
  };
  return { settings, draft, analytics, emit: vi.fn() };
});

vi.mock('@wailsio/runtime', () => ({ Events: { Emit: mocks.emit } }));
vi.mock('../../src/features/analytics/queries', () => ({
  analyticsKey: ['analytics'],
  getWidget: () => ({ queryKey: ['analytics'], queryFn: () => Promise.resolve(mocks.analytics) }),
  subscribeAnalytics: () => () => {},
}));
vi.mock('../../src/features/display/queries', () => ({
  getPreview: () => ({ queryKey: ['preview'], queryFn: () => Promise.resolve('preview') }),
  previewKey: ['preview'],
  subscribePreview: () => () => {},
}));
vi.mock('../../src/usecases/configure-hub/SettingsDraft', async () => {
  const { useState } = await import('react');
  return {
    useSettingsDraft() {
      const [widget, setWidget] = useState(mocks.settings.widget);
      return { widget, displayOffHint: mocks.settings.displayOffHint, setWidget(change: Partial<typeof widget>) {
        mocks.draft.setWidget(change);
        setWidget({ ...widget, ...change });
      } };
    },
  };
});

function renderWidget() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(<DesktopWidget />, {
    wrapper: ({ children }) => <QueryClientProvider client={queryClient}><MantineProvider>{children}</MantineProvider></QueryClientProvider>,
  });
}

describe('DesktopWidget compact views', () => {
  afterEach(() => cleanup());

  beforeEach(() => {
    mocks.settings.widget = { enabled: true, mode: 'compact', view: 'usage' };
    mocks.settings.displayOffHint = undefined;
    mocks.draft.widget = mocks.settings.widget;
    mocks.draft.setWidget.mockClear();
    mocks.emit.mockClear();
  });

  it.each(['compact', 'theme'])('replaces cached %s data with the saved Display off instructions', async mode => {
    mocks.settings.widget.mode = mode;
    const { rerender } = renderWidget();
    if (mode === 'compact') await screen.findByText('$0.95');
    else await screen.findByAltText('Desktop widget theme preview');
    mocks.settings.displayOffHint = 'Turn on Display in Connection.';
    rerender(<DesktopWidget />);
    expect(screen.getByText('Display off')).toBeVisible();
    expect(screen.getByText(mocks.settings.displayOffHint)).toBeVisible();
    expect(screen.queryByText(/waiting|\$0\.95/i)).not.toBeInTheDocument();
    expect(screen.queryByAltText('Desktop widget theme preview')).not.toBeInTheDocument();
  });

  it.each(['compact', 'theme'])('opens the dashboard from the arrow and background in %s mode', async mode => {
    mocks.settings.widget.mode = mode;
    renderWidget();
    const open = await screen.findByRole('button', { name: 'Open dashboard' });
    expect(open).toHaveAttribute('title', 'Open dashboard');
    fireEvent.click(open);
    expect(mocks.emit).toHaveBeenCalledWith('widget:open-dashboard', null);
    fireEvent.doubleClick(screen.getByLabelText('Desktop widget'));
    expect(mocks.emit).toHaveBeenCalledTimes(2);
    fireEvent.doubleClick(open);
    if (mode === 'compact') fireEvent.doubleClick(screen.getByRole('combobox'));
    expect(mocks.emit).toHaveBeenCalledTimes(2);
    expect(mocks.draft.setWidget).not.toHaveBeenCalled();
  });

  it('restores a saved Usage view and keeps the compact summary readable', async () => {
    renderWidget();

    expect(await screen.findByRole('combobox')).toHaveValue('usage');
    expect(await screen.findByText('$0.95')).toBeVisible();
    expect(screen.getByText('68%')).toBeVisible();
  });

  it('switches views from the footer and persists the selected view', async () => {
    renderWidget();

    await screen.findByText('$0.95');
    fireEvent.change(screen.getByRole('combobox'), { target: { value: 'limits' } });

    expect(screen.getByRole('combobox')).toHaveValue('limits');
    expect(screen.getByLabelText('Usage limits list')).toBeVisible();
    expect(mocks.draft.setWidget).toHaveBeenCalledWith({ view: 'limits' });
    expect(screen.getByText('Claude with a deliberately long provider name')).toBeVisible();
  });

  it('shows Limits first, with the plan, allowance and daily totals together', async () => {
    mocks.settings.widget.view = 'limits';
    renderWidget();
    expect(screen.getAllByRole('option')[0]).toHaveAccessibleName('Limits');
    expect(await screen.findByText('Max')).toBeVisible();
    expect(screen.getByTitle('Remaining')).toBeVisible();
    expect(screen.getByTitle('Remaining')).toHaveTextContent('68%');
    expect(screen.getByText('4h 55m')).toBeVisible();
    expect(screen.getByText('$0.95')).toBeVisible();
  });

  it('pages through hidden limits, offers a return to the top, and hides navigation when all plans fit', async () => {
    mocks.settings.widget.view = 'limits';
    renderWidget();
    const list = await screen.findByLabelText('Usage limits list');
    const cue = /more (plan|limits)/i;
    expect(screen.queryByRole('button', { name: cue })).toBeNull();

    // jsdom does not lay out the widget. Simulate a title moving above the fold.
    const title = screen.getByText('Max').parentElement!;
    const rect = vi.spyOn(title, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 10, 100, 20));
    const panel = screen.getByRole('region', { name: 'limits' });
    Object.defineProperty(panel, 'clientHeight', { value: 150, configurable: true });
    Object.defineProperty(title, 'offsetHeight', { value: 26 });
    Object.defineProperties(list, { clientHeight: { value: 120 }, scrollHeight: { value: 200 } });
    list.scrollBy = vi.fn();
    list.scrollTo = vi.fn();
    fireEvent.resize(window);
    fireEvent.click(screen.getByRole('button', { name: '1 more plan' }));
    expect(list.scrollBy).toHaveBeenCalledWith({ top: 94 });

    rect.mockReturnValue(new DOMRect(0, -40, 100, 20));
    fireEvent.scroll(list, { target: { scrollTop: 50 } });
    expect(screen.getByRole('button', { name: 'More limits' })).toBeVisible();
    fireEvent.scroll(list, { target: { scrollTop: 80 } });
    fireEvent.click(screen.getByRole('button', { name: 'Back to top' }));
    expect(list.scrollTo).toHaveBeenCalledWith({ top: 0 });

    Object.defineProperty(panel, 'clientHeight', { value: 200 });
    fireEvent.resize(window);
    expect(screen.queryByRole('button', { name: /back to top|more/i })).toBeNull();
  });

  it('keeps all views in a native keyboard-accessible selector', async () => {
    renderWidget();
    const select = await screen.findByRole('combobox', { name: 'Widget view' });
    expect(screen.getAllByRole('option').map(o => o.textContent)).toEqual(['Limits', 'Usage', 'Devices']);
    fireEvent.change(select, { target: { value: 'devices' } });
    expect(select).toHaveValue('devices');
    expect(mocks.draft.setWidget).toHaveBeenLastCalledWith({ view: 'devices' });
  });

  it('retains the theme preview without exposing compact tabs', async () => {
    mocks.settings.widget = { enabled: true, mode: 'theme', view: 'usage' };
    renderWidget();

    await waitFor(() => expect(screen.getByAltText('Desktop widget theme preview')).toBeVisible());
    expect(screen.queryByRole('combobox')).not.toBeInTheDocument();
  });
});

describe('normalizeWidgetView', () => {
  it('uses Limits for missing or unsupported settings', () => {
    expect(normalizeWidgetView(undefined)).toBe('limits');
    expect(normalizeWidgetView('unknown')).toBe('limits');
    expect(normalizeWidgetView('devices')).toBe('devices');
  });
});
