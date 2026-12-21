import { defineConfig, devices } from '@playwright/test';

const displaySpecs = [
  '**/利用状況をUSBディスプレイに表示する/**',
  '**/USBディスプレイの焼き付きを防ぐ/**',
  '**/Style一覧を閲覧する/**',
  '**/Styleを追加する/**',
  '**/Styleを削除する/**',
  '**/設定を編集する/表示と離席の設定を編集する.spec.ts',
  '**/利用状況の取得元と表示先を設定する/ローカルを取得元にして表示先を保存する.spec.ts',
];

export default defineConfig({
  testDir: './tests/e2e', fullyParallel: false, workers: 4, retries: 0,
  // Avoid competing renderers during time-sensitive preview and page-cycle checks.
  projects: [
    { name: 'app', testIgnore: displaySpecs },
    ...(process.env.CI ? [] : [{ name: 'TURZX', testMatch: displaySpecs, workers: 1 }]),
  ],
  use: {
    ...devices['Desktop Chrome'], headless: true, trace: { mode: 'retain-on-failure', screenshots: false },
    launchOptions: {
      executablePath: process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH,
      ignoreDefaultArgs: process.env.PLAYWRIGHT_IGNORE_DISABLE_EXTENSIONS === '1' ? ['--disable-extensions'] : undefined,
    },
  },
  reporter: [['list']], outputDir: 'test-results',
});
