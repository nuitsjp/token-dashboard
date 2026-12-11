import { defineConfig } from 'vite';
import type { View } from './bindings/token-monitor-turzx/internal/settings/models';
import type { Status } from './bindings/token-monitor-turzx/internal/updates/models';
import type { StyleDefinition } from './src/features/styles/catalog';
import gauges from '../themes/gauges/theme.json';
import app from './vite.config';

const settings: View = {
  source: 'Local', url: '', tokenSet: false, displayID: '', displays: [],
  limitStyle: gauges.id, cycle: true, cycleSeconds: 10, serviceCycleSeconds: 10,
  awayMinutes: 10, presentation: { reverse180: false, blankOnUpdate: false, skipFull5h: false, services: null },
  themes: [gauges], compatibleThemeIDs: [gauges.id], generation: 1, outputWarning: '',
};

const preview = 'data:image/svg+xml;base64,' + Buffer.from(
  '<svg xmlns="http://www.w3.org/2000/svg" width="480" height="116"><rect width="100%" height="100%" fill="#121821"/><text x="24" y="62" fill="#e6edf3" font-size="18">Usage Limits</text><path d="M266 76a30 30 0 1 1 60 0" fill="none" stroke="#7466e0" stroke-width="7"/></svg>',
).toString('base64');

const replies = new Map<string, unknown>([
  ['settings.Service.Get', settings],
  ['display.Service.Preview', preview],
  ['display.Service.StylePreview', preview],
  ['display.Service.Limits', []],
  ['desktop.Service.GetInfo', { version: '0.0.0', diagnosticsAvailable: true }],
  ['desktop.Service.Ready', null],
  ['updates.Service.GetStatus', {
    configured: false, available: false, version: '', notes: '', phase: 'idle', downloaded: 0, total: 0,
  } satisfies Status],
]);

export default defineConfig(env => {
  const config = app(env);
  return {
    ...config,
    plugins: [...(config.plugins ?? []), {
      name: 'unavailable-styles-fixture',
      configureServer(server) {
        const styles: StyleDefinition[] = [
          { id: 'legacy-gauges', name: 'Legacy Gauges', unavailable: true },
          { id: 'unreadable-style', name: 'unreadable-style', unavailable: true },
        ];
        server.middlewares.use('/wails/runtime', async (request, response, next) => {
          if (request.method !== 'POST') return next();
          const chunks: Buffer[] = [];
          for await (const chunk of request) chunks.push(chunk);
          let call: { methodName?: string; args?: unknown[] } | undefined;
          try {
            call = JSON.parse(Buffer.concat(chunks).toString()).args;
          } catch {
            response.statusCode = 400;
            response.end('Invalid runtime request.');
            return;
          }
          const method = call?.methodName?.replace('token-monitor-turzx/internal/', '') ?? '';
          const id = call?.args?.[0];
          response.setHeader('Content-Type', 'application/json');
          if (method === 'styles.Service.List') {
            response.end(JSON.stringify(styles));
          } else if (method === 'styles.Service.Delete') {
            const index = styles.findIndex(style => style.id === id);
            if (index < 0) {
              response.statusCode = 400;
              response.end(JSON.stringify({ kind: 'RuntimeError', message: 'Could not delete the style.' }));
              return;
            }
            styles.splice(index, 1);
            response.end('null');
          } else if (replies.has(method) && !(method === 'display.Service.StylePreview' && styles.some(style => style.id === id))) {
            response.end(JSON.stringify(replies.get(method)));
          } else {
            response.statusCode = 404;
            response.end(JSON.stringify({ kind: 'ReferenceError', message: 'This call is unavailable in the Styles preview.' }));
          }
        });
      },
    }],
  };
});
