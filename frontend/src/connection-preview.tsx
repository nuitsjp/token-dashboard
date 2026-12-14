// Standalone Vite entry. The application entry never imports this data.
import { createRoot } from 'react-dom/client';
import { MantineProvider } from '@mantine/core';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import '@mantine/core/styles.css';
import './style.css';
import { settingsKey } from './features/settings/queries';
import { ExitProvider } from './shared/ExitContext';
import { ConnectionSettings } from './usecases/configure-hub/ConfigureHub';
import { SettingsDraftProvider } from './usecases/configure-hub/SettingsDraft';
import type { NetworkConnection } from './usecases/configure-hub/connectionGraph';

const builtin = new URLSearchParams(location.search).has('builtin');
const source = builtin ? 'Local' : 'Hub';
const hubId = builtin ? 'studio-hub' : 'ubuntu-01';
const url = 'https://example.invalid';
const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
client.setQueryData(settingsKey, {
  generation: 1, source, url, tokenSet: true,
  roles: {
    nodeId: 'studio', nodeName: 'Studio PC', hubEnabled: builtin, hubId: builtin ? hubId : '',
    collectorEnabled: true, upstreamEnabled: !builtin, useDisplayHub: !builtin, upstreamUrl: url, upstreamTokenSet: true,
  },
});

function publish(delta: number) {
  const data: NetworkConnection = {
    source, hubId, readOK: true, listenOK: builtin || null, collectOK: true, sendOK: !builtin || null,
    todayTokens: 4800000 + delta,
    devices: [
      { nodeId: 'desktop', nodeName: 'Desktop A', todayTokens: 1200000, status: 'online', displaySource: 'parent' },
      { nodeId: 'office', nodeName: 'office-01', todayTokens: 0, status: 'online', via: ['office-01'],
        hostedHubId: 'office-01', displaySource: 'local' },
      { nodeId: 'server', nodeName: 'Server C', todayTokens: 1300000, status: 'online', via: ['office-01'] },
      { nodeId: 'travel', nodeName: 'Laptop D', todayTokens: 500000, status: 'offline', via: ['office-01'], displaySource: 'parent' },
      { nodeId: 'laptop', nodeName: 'Laptop B', todayTokens: 850000 + delta, status: 'online', displaySource: 'parent' },
      { nodeId: 'studio', nodeName: 'Studio PC', todayTokens: 950000, status: 'online' },
    ],
  };
  client.setQueryData(['connection', 1], data);
}
publish(0);
let tick = 0;
const timer = setInterval(() => publish(++tick % 2 * 10000), 8000);
if (import.meta.hot) import.meta.hot.dispose(() => clearInterval(timer));

createRoot(document.getElementById('root')!).render(
  <MantineProvider forceColorScheme="dark" theme={{ primaryColor: 'violet', defaultRadius: 'lg' }}>
    <QueryClientProvider client={client}>
      <ExitProvider><SettingsDraftProvider><ConnectionSettings previewOnly /></SettingsDraftProvider></ExitProvider>
    </QueryClientProvider>
  </MantineProvider>,
);
