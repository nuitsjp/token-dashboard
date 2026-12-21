import { defineConfig, devices } from '@playwright/test';
export default defineConfig({
  testDir: './tests/e2e', fullyParallel: false, workers: 4, retries: 0,
  // Keep USB display and preview checks in local verification only.
  testIgnore: process.env.CI ? [
    '**/利用状況をUSBディスプレイに表示する/**',
    '**/USBディスプレイの焼き付きを防ぐ/**',
    '**/Style一覧を閲覧する/**',
    '**/Styleを追加する/**',
    '**/Styleを削除する/**',
    '**/設定を編集する/表示と離席の設定を編集する.spec.ts',
    '**/利用状況の取得元と表示先を設定する/ローカルを取得元にして表示先を保存する.spec.ts',
  ] : [],
  use: {
    baseURL: 'http://127.0.0.1:34115', ...devices['Desktop Chrome'], headless: true, trace: { mode: 'retain-on-failure', screenshots: false },
    launchOptions: {
      executablePath: process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH,
      ignoreDefaultArgs: process.env.PLAYWRIGHT_IGNORE_DISABLE_EXTENSIONS === '1' ? ['--disable-extensions'] : undefined,
    },
  },
  // Native tests launch their own desktop app. A web server would also lock bin/tokscale.exe.
  webServer: process.env.DESKTOP_E2E === '1' || process.env.STYLE_E2E === '1' || process.env.BACKGROUND_E2E === '1' ? undefined : {
    command: 'node ../scripts/e2e-server.mjs', url: 'http://127.0.0.1:34115/health', reuseExistingServer: false, timeout: 60_000,
  },
  reporter: [['list']], outputDir: 'test-results',
});
