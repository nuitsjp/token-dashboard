import { MantineProvider } from '@mantine/core';
import '@mantine/core/styles.css';
import { createRoot } from 'react-dom/client';
import { useState } from 'react';
import type { View } from '@bindings/token-monitor-turzx/internal/settings/models';
import type { LimitContract, ServiceChoice, Theme } from '@bindings/token-monitor-turzx/internal/display/models';
import { DisplayEditor } from './usecases/configure-hub/DisplayEditor';
import './style.css';

const initial: Pick<
  View,
  'displayID' | 'limitStyle' | 'cycle' | 'cycleSeconds' | 'serviceCycleSeconds' | 'awayMinutes' | 'presentation'
> = {
  displayID: 'wide',
  limitStyle: 'gauges',
  cycle: false,
  cycleSeconds: 10,
  serviceCycleSeconds: 10,
  awayMinutes: 10,
  presentation: { reverse180: false, blankOnUpdate: false, skipFull5h: false, services: {} },
};
const displays: NonNullable<View['displays']> = [
  { deviceID: 'wide', name: 'TURZX · 9.2″', connected: true },
  { deviceID: 'small', name: 'TURZX · 3.5″', connected: true },
];
const wide: Theme[] = [
  { id: 'gauges', name: 'Gauges', width: 1920, height: 462, dataLayout: 'gauges' },
  { id: 'bars', name: 'Bars', width: 1920, height: 462, dataLayout: 'bars' },
];
const small: Theme[] = [
  { id: 'gauges-35-landscape', name: 'Gauges Landscape', width: 480, height: 320, dataLayout: 'service-gauges' },
  { id: 'bars-35-landscape', name: 'Bars Landscape', width: 480, height: 320, dataLayout: 'service-bars' },
  { id: 'gauges-35-portrait', name: 'Gauges Portrait', width: 320, height: 480, dataLayout: 'service-gauges' },
  { id: 'bars-35-portrait', name: 'Bars Portrait', width: 320, height: 480, dataLayout: 'service-bars' },
];
const samples: Theme[] = [
  { id: 'aurora', name: 'Aurora', width: 1920, height: 462, dataLayout: 'gauges' },
  { id: 'terminal', name: 'Terminal', width: 480, height: 320, dataLayout: 'service-bars' },
];
const limits: LimitContract[] = [
  {
    provider: 'Claude',
    plan: 'Pro',
    windows: [
      { key: 'claude5', name: '5-hour', remainingPercent: 82, shown: true },
      { key: 'claude7', name: 'Weekly', remainingPercent: 34, shown: true },
    ],
  },
  {
    provider: 'Codex',
    plan: 'Pro',
    windows: [
      { key: 'codex5', name: '5-hour', remainingPercent: 64, shown: true },
      { key: 'codex7', name: 'Weekly', remainingPercent: 77, shown: true },
    ],
  },
  {
    provider: 'Gemini',
    plan: 'Pro',
    windows: [{ key: 'gemini', name: 'Weekly', remainingPercent: 91, shown: true }],
  },
  {
    provider: 'Cursor',
    plan: 'Pro',
    windows: [{ key: 'cursor', name: 'Monthly', remainingPercent: 18, shown: true }],
  },
];
const services: ServiceChoice[] = [
  { id: 'Claude', enabled: true, content: 'Both' },
  { id: 'Codex', enabled: true, content: 'Both' },
  { id: 'Gemini', enabled: true, content: 'Both' },
  { id: 'Cursor', enabled: true, content: 'Both' },
];
const defaults = { settings: initial, limits, services, added: [] as Theme[] };
const key = 'usb-display-preview';
function Preview() {
  const [data, setData] = useState<typeof defaults>(
    () => JSON.parse(sessionStorage.getItem(key) ?? 'null') ?? defaults,
  );
  const compact = data.settings.displayID === 'small';
  const builtin = compact ? small : wide;
  const sample = samples[compact ? 1 : 0];
  function save(change: Partial<typeof defaults>) {
    const next = { ...data, ...change };
    sessionStorage.setItem(key, JSON.stringify(next));
    setData(next);
  }
  return (
    <DisplayEditor
      {...data}
      displays={displays}
      builtin={builtin}
      onChange={(patch) => save({ settings: { ...data.settings, ...patch } })}
      onDevice={(displayID) =>
        save({
          settings: {
            ...data.settings,
            displayID,
            limitStyle: displayID === 'small' ? 'gauges-35-landscape' : 'gauges',
          },
        })
      }
      onShown={({ keys, shown }) =>
        save({
          limits: data.limits.map((contract) => ({
            ...contract,
            windows: contract.windows?.map((w) => (keys.includes(w.key) ? { ...w, shown } : w)) ?? null,
          })),
        })
      }
      onServices={(services) => save({ services })}
      onAdd={() => save({ added: [...data.added, sample] })}
      onDelete={(id) => save({ added: data.added.filter((t) => t.id !== id) })}
      footer={
        <>
          <small>MOCK · Sample data</small>
          <button onClick={() => save(defaults)}>Reset sample</button>
        </>
      }
    />
  );
}
if (import.meta.env.DEV) {
  const root = createRoot(document.getElementById('root')!);
  root.render(
    <MantineProvider forceColorScheme="dark">
      <Preview />
    </MantineProvider>,
  );
  import.meta.hot?.dispose(() => root.unmount());
}
