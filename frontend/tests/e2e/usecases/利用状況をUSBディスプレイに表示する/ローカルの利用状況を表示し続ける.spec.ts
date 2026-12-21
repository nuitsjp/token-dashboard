import { test, expect, type Page } from '@playwright/test';
import { appendFileSync, existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { requireDisplay } from '../../support/displays';
import { saveLargeDisplayFixture, startServer } from '../../support/server';
import { startHub } from '../../support/hub';
import { watchTokscale } from '../../support/processes';
import { fetchRecordedFrames } from '../../support/shift';
import { localHome, shortPoll as poll } from '../../support/local';

// The server build has no task tray and no TURZX output. Opening the page stands in for opening
// the window, and stopping the process for Exit. tokscale reads a Claude Code log in a separate
// home folder instead of this PC's usage, and has no Cursor account there. The tokens are checked
// by the width of each number on the 1920x462 image: a longer number is wider.
const background = [15, 17, 23];
const line = [42, 47, 58]; // the divider between Tokens and Usage Limits
const tokenRows = { today: [0, 75, 350, 110], month: [0, 215, 350, 250], all: [0, 355, 350, 390] } as const;

async function preview(page: Page) {
  const image = page.getByRole('img', { name: 'Display preview' });
  await expect(image).toBeVisible();
  return (await image.getAttribute('src')) ?? '';
}

// Returns the divider colour and the width of the drawn pixels in each token row.
async function inspect(page: Page, recordedPNG?: string) {
  return page.evaluate(async ({ src, rows }) => {
    const img = new Image();
    img.src = src;
    await img.decode();
    const canvas = document.createElement('canvas');
    canvas.width = img.naturalWidth;
    canvas.height = img.naturalHeight;
    const context = canvas.getContext('2d')!;
    context.drawImage(img, 0, 0);
    const widths: Record<string, number> = {};
    for (const [name, [left, top, right, bottom]] of Object.entries(rows)) {
      const data = context.getImageData(left, top, right - left, bottom - top).data;
      let min = Infinity;
      let max = -Infinity;
      for (let i = 0; i < data.length; i += 4) {
        if (data[i] === 15 && data[i + 1] === 17 && data[i + 2] === 23) continue;
        const x = left + ((i / 4) % (right - left));
        min = Math.min(min, x);
        max = Math.max(max, x);
      }
      widths[name] = max - min;
    }
    return { divider: [...context.getImageData(356, 231, 1, 1).data.slice(0, 3)], ...widths } as { divider: number[]; today: number; month: number; all: number };
  }, { src: recordedPNG ? `data:image/png;base64,${recordedPNG}` : await preview(page), rows: tokenRows });
}

// One assistant message of a Claude Code log with the given input tokens.
let messages = 0;
function message(at: Date, input: number, output = 0, cacheRead = 0, cacheWrite = 0) {
  messages++;
  return JSON.stringify({
    type: 'assistant', timestamp: at.toISOString(), requestId: `request-${messages}`, sessionId: 'session',
    message: { id: `message-${messages}`, model: 'claude-sonnet-4-5', usage: { input_tokens: input, output_tokens: output, cache_read_input_tokens: cacheRead, cache_creation_input_tokens: cacheWrite } },
  }) + '\n';
}

test('ローカルの利用記録の変化に合わせて表示を更新し、取得元を変えると取得を止める', async ({ page }) => {
  requireDisplay('9.2');
  test.setTimeout(120_000);
  const dataDir = mkdtempSync(join(tmpdir(), 'turzx-local-usage-e2e-'));
  const { home, env } = localHome();
  const sessions = join(home, '.claude', 'projects', 'e2e');
  const log = join(sessions, 'session.jsonl');
  mkdirSync(sessions, { recursive: true });
  const now = new Date();
  const yesterday = new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1, 12);
  const sameMonth = yesterday.getMonth() === now.getMonth();
  // Today 1,000, yesterday 100,000 and 60 days ago 10,000,000 tokens.
  appendFileSync(log, message(new Date(now.getFullYear(), now.getMonth(), now.getDate() - 60, 12), 10_000_000)
    + message(yesterday, 100_000) + message(now, 100, 200, 300, 400));
  const hub = await startHub();
  let server: Awaited<ReturnType<typeof startServer>> | undefined;
  let tokscale: ReturnType<typeof watchTokscale> | undefined;
  let shown = { today: 0, month: 0, all: 0 };
  let idleFrom = 0;
  try {
    await test.step('分岐条件', async () => {
      // No settings are saved, so the source is Local.
      expect(existsSync(join(dataDir, 'settings.json'))).toBe(false);
    });

    await test.step('手順1', async () => {
      saveLargeDisplayFixture(dataDir);
      server = await startServer(dataDir, 34121, env);
      tokscale = watchTokscale(server.pid);
      await page.goto(server.url);
      await page.getByRole('button', { name: 'Bars', exact: true }).click();
      await page.getByRole('link', { name: 'Connection' }).click();
      await expect(page.getByRole('switch', { name: 'Collector', exact: true })).toHaveAttribute('aria-checked', 'true');
      await page.getByRole('link', { name: 'USB Display' }).click();
      // Local data can arrive before navigation finishes. Inspect the actual
      // startup frame for the waiting state, then check the live preview below.
      const [initial] = await fetchRecordedFrames(server.url);
      expect(initial.request.data.available).toBe(false);
      expect(initial.png).toBeTruthy();
      expect((await inspect(page, initial.png)).divider).toEqual(background);
    });

    await test.step('手順2', async () => {
      await expect.poll(async () => (await inspect(page)).divider, { timeout: 30_000 }).toEqual(line);
      const first = await inspect(page);
      // 1,000 < 101,000 < 10,101,000. On the first of a month, yesterday is in the last month.
      if (sameMonth) expect(first.today).toBeLessThan(first.month);
      else expect(first.month).toBe(first.today);
      expect(first.month).toBeLessThan(first.all);
      shown = first;
    });

    await test.step('手順3', async () => {
      // Today becomes 1,001,000 tokens.
      appendFileSync(log, message(new Date(), 1_000_000));
      await expect.poll(async () => (await inspect(page)).today, { timeout: 60_000 }).toBeGreaterThan(shown.today);
      const changed = await inspect(page);
      expect(changed.month).toBeGreaterThan(shown.month);
      shown = changed;
      // Wait for a fresh process sample before timing the next interval.
      // PowerShell and the first CIM query may still be starting on CI.
      await tokscale!.running();
      idleFrom = Date.now();
    });

    await test.step('手順4', async () => {
      // Without log changes, only the limits are read again.
      await expect.poll(() => tokscale!.runs('usage --json').filter(run => run.start > idleFrom).length, { timeout: poll * 10 }).toBeGreaterThanOrEqual(1);
      expect(tokscale!.runs('graph --no-spinner').filter(run => run.start > idleFrom)).toEqual([]);
      const idle = await inspect(page);
      expect([idle.today, idle.month, idle.all]).toEqual([shown.today, shown.month, shown.all]);
    });

    await test.step('手順5', async () => {
      // The date can not be moved here. Today and Month split the log by this PC's local date,
      // which is what the count after midnight uses: yesterday's 100,000 tokens are not Today.
      const current = await inspect(page);
      if (sameMonth) expect(current.today).toBeLessThanOrEqual(current.month);
      expect(current.today).toBeLessThan(current.all);
    });

    await test.step('手順6', async () => {
      await page.getByRole('link', { name: 'Connection' }).click();
      await page.getByRole('switch', { name: 'Usage upload', exact: true }).click();
      await page.getByLabel('Hub URL').fill(hub.url);
      await page.getByLabel('Send token', { exact: true }).fill('e2e-ingest');
      await page.getByLabel(/Read token/).fill('e2e-hub-token');
      await page.getByRole('button', { name: 'Save' }).click();
      await expect(page.getByText('Saved.')).toBeVisible();
      await expect.poll(() => hub.streams(), { timeout: 10_000 }).toBeGreaterThan(0);
      // Uploading still needs local collection. Turn off the last producer to stop it.
      await page.getByRole('switch', { name: 'Collector', exact: true }).click();
      await expect(page.getByRole('switch', { name: 'Usage upload', exact: true })).toBeDisabled();
      await page.getByRole('button', { name: 'Save' }).click();
      await expect(page.getByText('Saved.')).toBeVisible();
      await page.getByRole('link', { name: 'USB Display' }).click();
      await expect.poll(() => tokscale!.running(), { timeout: 5_000 }).toBe(false);
      const stoppedAt = Date.now();
      await page.waitForTimeout(poll * 2);
      expect([...tokscale!.runs('graph --no-spinner'), ...tokscale!.runs('usage --json')].filter(run => run.end >= stoppedAt)).toEqual([]);
      await server!.stop();
      expect(await tokscale!.running()).toBe(false);
    });

    await test.step('受け入れ条件', async () => {
      // Sampling can miss a short run, so the overlap and the 10 seconds between graphs are
      // checked by the Go tests of internal/localusage, which record every run.
      // Without a Cursor account, the start's sync turns syncing off once, without retries.
      const logs = readFileSync(join(dataDir, 'logs', 'app.jsonl'), 'utf8');
      expect(logs.match(/"cursor_sync_disabled"/g) ?? []).toHaveLength(1);
      expect(logs).not.toContain('cursor_sync_failed');
      // tokscale keeps its caches in the app's folder, not in the home folder.
      expect(readdirSync(join(dataDir, 'tokscale')).length).toBeGreaterThan(0);
      expect(existsSync(join(home, '.config', 'tokscale', 'cache'))).toBe(false);
    });
  } finally {
    tokscale?.stop();
    await server?.stop();
    await hub.close();
    rmSync(dataDir, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
    rmSync(home, { recursive: true, force: true });
  }
});
