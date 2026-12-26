import { execFileSync, spawnSync } from 'node:child_process';
import { copyFileSync, mkdtempDisposableSync, readdirSync, readFileSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, relative, resolve } from 'node:path';

// Wails enables Network for request cancellation. It needs the events, but
// never reads the response bodies WebView2 keeps for the Network inspector.
const wails = 'github.com/wailsapp/wails/v3';
const { Version, Dir } = JSON.parse(execFileSync('go', ['mod', 'download', '-json', wails]));
const file = 'pkg/application/request_cancellation_windows.go';
const enable = '{"Network.enable", struct{}{}},';
const source = readFileSync(join(Dir, file), 'utf8');
if (Version !== 'v3.0.0-beta.23' || source.split(enable).length !== 2) {
  throw new Error('Review the WebView2 Network.enable limits after the Wails update.');
}

const temp = mkdtempDisposableSync(join(tmpdir(), 'token-dashboard-wails-'));
try {
  // Go disallows overlays in the module cache. Map a virtual local module to
  // the original files and override just the WebView2 hooks. Keep the E2E app ID.
  const args = process.argv.slice(2);
  const i = args.indexOf('-overlay');
  const overlay = i < 0 ? { Replace: {} } : JSON.parse(readFileSync(args.splice(i, 2)[1], 'utf8'));
  const local = './.tools/wails-webview';
  overlay.Replace[resolve(local, 'go.mod')] = join(Dir, 'go.mod');
  for (const part of ['internal', 'pkg']) {
    for (const f of readdirSync(join(Dir, part), { recursive: true, withFileTypes: true })) {
      if (!f.isFile()) continue;
      const path = join(f.parentPath, f.name);
      overlay.Replace[resolve(local, relative(Dir, path))] = path;
    }
  }
  const patched = join(temp.path, 'network.go');
  writeFileSync(patched, source.replace(enable,
    '{"Network.enable", map[string]int{"maxTotalBufferSize": 65536, "maxResourceBufferSize": 16384}},'));
  overlay.Replace[resolve(local, file)] = patched;

  // The same controller handles native collapse, minimise and restore.
  const edge = 'internal/webview2/pkg/edge';
  const chromium = readFileSync(join(Dir, edge, 'chromium.go'), 'utf8');
  const visibility = /return e\.controller\.PutIsVisible\((true|false)\)/g;
  if (chromium.match(visibility)?.length !== 2) {
    throw new Error('Review the WebView2 visibility hooks after the Wails update.');
  }
  const controller = join(temp.path, 'chromium.go');
  writeFileSync(controller, chromium.replace(visibility, 'return e.setWindowVisibility($1)'));
  overlay.Replace[resolve(local, edge, 'chromium.go')] = controller;
  overlay.Replace[resolve(local, edge, 'memory_windows.go')] = resolve('build/windows/_webview2/memory_windows.go');

  const mapping = join(temp.path, 'overlay.json');
  writeFileSync(mapping, JSON.stringify(overlay));
  const mod = join(temp.path, 'desktop.mod');
  writeFileSync(mod, readFileSync('go.mod', 'utf8') + `\nreplace ${wails} => ${local}\n`);
  copyFileSync('go.sum', join(temp.path, 'desktop.sum'));
  const result = spawnSync('go', ['build', '-modfile', mod, '-overlay', mapping, ...args], { stdio: 'inherit' });
  if (result.error) throw result.error;
  process.exitCode = result.status ?? 1;
} finally {
  temp.remove();
}
