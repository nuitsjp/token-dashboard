import { MantineProvider } from '@mantine/core';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { BackgroundOperation } from '../../src/usecases/configure-hub/BackgroundOperation';

const api = vi.hoisted(() => ({ GetBackground: vi.fn(), SwitchBackground: vi.fn() }));
vi.mock('@bindings/token-monitor-turzx/internal/desktop/service', () => api);
vi.mock('@wailsio/runtime', () => ({}));

afterEach(() => { cleanup(); vi.resetAllMocks(); });

function openSettings() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}>
    <MantineProvider><BackgroundOperation /></MantineProvider>
  </QueryClientProvider>);
}

it('keeps the selected service when Windows reports that it is stopped', async () => {
  api.GetBackground.mockResolvedValue({ mode: 'service', status: 'stopped' });
  openSettings();
  expect(await screen.findByRole('status')).toHaveTextContent('Stopped');
  expect(screen.getByLabelText('Windows service')).toBeChecked();
  expect(api.SwitchBackground).not.toHaveBeenCalled();
});

it('returns to the previous selection when the administrator cancels', async () => {
  const tray = { mode: 'tray', status: 'running' };
  api.GetBackground.mockResolvedValue(tray);
  // The desktop returns its actual state when Windows cancels the elevation.
  api.SwitchBackground.mockResolvedValue(tray);
  openSettings();
  fireEvent.click(await screen.findByLabelText('Windows service'));
  await vi.waitFor(() => expect(api.SwitchBackground).toHaveBeenCalledWith('service'));
  expect(await screen.findByText('Running')).toBeVisible();
  expect(screen.getByLabelText('System tray')).toBeChecked();
  expect(screen.queryByRole('alert')).toBeNull();
});

it('shows the error and the observed registration if restoration also failed', async () => {
  api.GetBackground.mockResolvedValueOnce({ mode: 'tray', status: 'running' })
    .mockResolvedValue({ mode: 'service', status: 'error', detail: 'Service unavailable' });
  api.SwitchBackground.mockRejectedValue({ cause: { code: 'SERVICE_SWITCH', message: 'Could not remove service' } });
  openSettings();
  fireEvent.click(await screen.findByLabelText('Windows service'));
  expect(await screen.findByText('Could not remove service')).toBeVisible();
  expect(await screen.findByText('Service unavailable')).toBeVisible();
  expect(screen.getByRole('status')).toHaveTextContent('Error');
  expect(screen.getByLabelText('Windows service')).toBeChecked();
  expect(screen.getByLabelText('System tray')).toBeEnabled();
});
