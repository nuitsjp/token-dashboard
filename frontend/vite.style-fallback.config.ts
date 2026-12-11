import { defineConfig } from 'vite';
import type { View } from './bindings/token-monitor-turzx/internal/settings/models';
import type { Status } from './bindings/token-monitor-turzx/internal/updates/models';
import large from '../themes/gauges/theme.json';
import small from '../themes/services/gauges-35-landscape/theme.json';
import app from './vite.config';

function snapshot(theme: typeof large): View {
  const device = theme.id === large.id ? 'TURZX 9.2"' : 'TURZX 3.5"';
  const reason = theme.id === large.id ? 'could not be loaded' : 'could not be rendered';
  return {
    source: 'Hub', url: '', tokenSet: false, displayID: theme.id,
    displays: [{ deviceID: theme.id, name: device, connected: true }],
    limitStyle: theme.id, cycle: true, cycleSeconds: 10, serviceCycleSeconds: 10,
    awayMinutes: 10,
    presentation: { reverse180: false, blankOnUpdate: false, skipFull5h: false, services: null },
    themes: [theme], compatibleThemeIDs: [theme.id],
    generation: 1,
    outputWarning: `The selected style ${reason}. Switched to ${theme.name}.`,
  };
}

function preview(theme: typeof large) {
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="${theme.width}" height="${theme.height}" viewBox="0 0 480 ${480 * theme.height / theme.width}">
    <rect width="100%" height="100%" fill="#121821"/>
    <g fill="#e6edf3" font-family="sans-serif" font-size="12">
      <text x="18" y="22">Tokens</text>
      <text x="18" y="42">Today 12,345 · $0.21</text>
      <text x="200" y="22">Usage Limits</text>
      <text x="265" y="84" text-anchor="middle">75%</text>
    </g>
    <path d="M242 83a23 23 0 1 1 46 0" fill="none" stroke="#56c4a0" stroke-width="5"/>
  </svg>`;
  return 'data:image/svg+xml;base64,' + Buffer.from(svg).toString('base64');
}

const fixtures = new Map([large, small].map(theme => [theme.id, new Map<string, unknown>([
  ['settings.Service.Get', snapshot(theme)],
  ['display.Service.Preview', preview(theme)],
  ['display.Service.Limits', []],
  ['display.Service.Services', []],
  ['desktop.Service.GetInfo', { version: '0.0.0', diagnosticsAvailable: true }],
  ['desktop.Service.Ready', null],
  ['updates.Service.GetStatus', {
    configured: false, available: false, version: '', notes: '', phase: 'idle', downloaded: 0, total: 0,
  } satisfies Status],
])]));

export default defineConfig(env => {
  const config = app(env);
  return {
    ...config,
    plugins: [...(config.plugins ?? []), {
      name: 'style-fallback-fixture',
      configureServer(server) {
        server.middlewares.use('/wails/runtime', async (request, response, next) => {
          if (request.method !== 'POST') return next();
          const chunks: Buffer[] = [];
          for await (const chunk of request) chunks.push(chunk);
          let method: string | undefined;
          try {
            const { args } = JSON.parse(Buffer.concat(chunks).toString());
            method = args?.methodName?.replace('token-monitor-turzx/internal/', '');
          } catch {
            response.statusCode = 400;
            response.end('Invalid runtime request.');
            return;
          }
          const source = new URL(request.headers.referer ?? '/', 'http://localhost');
          const fixture = fixtures.get(source.searchParams.get('style') ?? '') ?? fixtures.get(large.id);
          response.setHeader('Content-Type', 'application/json');
          if (!method || !fixture?.has(method)) {
            response.statusCode = 404;
            response.end(JSON.stringify({ kind: 'ReferenceError', message: 'This call is unavailable in the style fallback preview.' }));
            return;
          }
          response.end(JSON.stringify(fixture.get(method)));
        });
      },
    }],
  };
});
