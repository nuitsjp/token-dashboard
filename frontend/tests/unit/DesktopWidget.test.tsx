import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { MantineProvider } from '@mantine/core';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { DesktopWidget, normalizeWidgetView } from '../../src/usecases/desktop-widget/DesktopWidget';

const mocks = vi.hoisted(() => {
  const settings = {
    widget: { enabled: true, mode: 'compact', view: 'usage' },
  };
  const draft = {
    widget: settings.widget,
    setWidget: vi.fn((change: Partial<typeof settings.widget>) => {
      draft.widget = { ...draft.widget, ...change };
      settings.widget = draft.widget;
    }),
  };
  const analytics = {
    source: 'Local',
    ready: true,
    periods: {
      today: { totalTokens: 64_000, costUsd: 0.95 },
      month: { totalTokens: 320_000, costUsd: 8.5 },
      allTime: { totalTokens: 900_000, costUsd: 24 },
    },
    limits: {
      providers: [
        {
          provider: 'Claude with a deliberately long provider name',
          accountLabel: 'work@example.com',
          planLabel: 'Max',
          windows: [{ kind: 'session', label: 'Long session window', showMeter: true, remainingPercent: 68, usedPercent: 32, resetsAt: null, windowMinutes: 300 }],
        },
        {
          provider: 'OpenAI',
          accountLabel: 'team@example.com',
          planLabel: 'Team',
          windows: [{ kind: 'weekly', label: 'Week', showMeter: true, remainingPercent: 42, usedPercent: 58, resetsAt: null, windowMinutes: 10_080 }],
        },
      ],
    },
    details: {
      generatedAt: '2026-12-12T00:00:00Z',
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
      models: null,
      clients: null,
      tokens: { input: 1, output: 1, cacheRead: 1, cacheWrite: 1, reasoning: 0 },
      cacheHitRate: 25,
      burnRate: { tokensPerMin: 240, costUsdPerHour: 0.18, windowMinutes: 10, computedAt: '2026-12-12T00:00:00Z' },
      onlineNodes: 1,
      totalNodes: 2,
    },
    tray: {
      ready: true, todayTokens: 64_000, todayCostUsd: 0.95, monthTokens: 320_000, monthCostUsd: 8.5,
      worstLimitLabel: 'Long session window', worstLimitRemaining: 68, severity: 'ok', onlineNodes: 1, totalNodes: 2, tooltip: 'ok',
    },
    notifications: [],
  };
  return { settings, draft, analytics, emit: vi.fn() };
});

vi.mock('@wailsio/runtime', () => ({ Events: { Emit: mocks.emit } }));
vi.mock('../../src/features/analytics/queries', () => ({
  analyticsKey: ['analytics'],
  getAnalytics: () => ({ queryKey: ['analytics'], queryFn: () => Promise.resolve(mocks.analytics) }),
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
      return { widget, setWidget(change: Partial<typeof widget>) {
        mocks.draft.setWidget(change);
        setWidget({ ...widget, ...change });
      } };
    },
  };
});

function renderWidget() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(<QueryClientProvider client={queryClient}><MantineProvider><DesktopWidget /></MantineProvider></QueryClientProvider>);
}

describe('DesktopWidget compact views', () => {
  afterEach(() => cleanup());

  beforeEach(() => {
    mocks.settings.widget = { enabled: true, mode: 'compact', view: 'usage' };
    mocks.draft.widget = mocks.settings.widget;
    mocks.draft.setWidget.mockClear();
    mocks.emit.mockClear();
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
    if (mode === 'compact') fireEvent.doubleClick(screen.getByRole('tab', { name: 'Limits' }));
    expect(mocks.emit).toHaveBeenCalledTimes(2);
    expect(mocks.draft.setWidget).not.toHaveBeenCalled();
  });

  it('restores a saved Usage view and keeps the compact summary readable', async () => {
    renderWidget();

    expect(await screen.findByRole('tab', { name: 'Usage' })).toHaveAttribute('aria-selected', 'true');
    expect(await screen.findByText('$0.95')).toBeVisible();
    expect(screen.getByText('68%')).toBeVisible();
  });

  it('switches views by click and persists the selected view', async () => {
    renderWidget();

    await screen.findByText('$0.95');
    fireEvent.click(screen.getByRole('tab', { name: 'Limits' }));

    expect(screen.getByRole('tab', { name: 'Limits' })).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByLabelText('Usage limits list')).toBeVisible();
    expect(mocks.draft.setWidget).toHaveBeenCalledWith({ view: 'limits' });
    expect(screen.getByText('Claude with a deliberately long provider name')).toBeVisible();
  });

  it('shows Limits first, with the plan, allowance and daily totals together', async () => {
    mocks.settings.widget.view = 'limits';
    renderWidget();
    expect(screen.getAllByRole('tab')[0]).toHaveAccessibleName('Limits');
    expect(await screen.findByText('Max')).toBeVisible();
    expect(screen.getByText('68%')).toBeVisible();
    expect(screen.getByText('$0.95')).toBeVisible();
  });

  it('supports arrow-key navigation across the three views', async () => {
    renderWidget();

    const usage = await screen.findByRole('tab', { name: 'Usage' });
    fireEvent.keyDown(usage, { key: 'ArrowLeft' });
    expect(screen.getByRole('tab', { name: 'Limits' })).toHaveAttribute('aria-selected', 'true');
    fireEvent.keyDown(screen.getByRole('tab', { name: 'Limits' }), { key: 'ArrowLeft' });
    expect(screen.getByRole('tab', { name: 'Devices' })).toHaveAttribute('aria-selected', 'true');
    expect(mocks.draft.setWidget).toHaveBeenLastCalledWith({ view: 'devices' });
  });

  it('retains the theme preview without exposing compact tabs', async () => {
    mocks.settings.widget = { enabled: true, mode: 'theme', view: 'usage' };
    renderWidget();

    await waitFor(() => expect(screen.getByAltText('Desktop widget theme preview')).toBeVisible());
    expect(screen.queryByRole('tablist')).not.toBeInTheDocument();
  });
});

describe('normalizeWidgetView', () => {
  it('uses Limits for missing or unsupported settings', () => {
    expect(normalizeWidgetView(undefined)).toBe('limits');
    expect(normalizeWidgetView('unknown')).toBe('limits');
    expect(normalizeWidgetView('devices')).toBe('devices');
  });
});
