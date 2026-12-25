import { expect, test } from '@playwright/test';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { startHub } from '../../support/hub';
import { shortIntervals } from '../../support/local';
import { startServer } from '../../support/server';

function todayKey(offsetDays = 0) {
  const d = new Date();
  d.setDate(d.getDate() + offsetDays);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
}

const M = 1_000_000;
const usage = (input: number, output: number, cacheRead: number, costUsd: number) =>
  ({ tokens: { input: input * M, output: output * M, cacheRead: cacheRead * M, cacheWrite: 0, reasoning: M }, costUsd });
type Usage = ReturnType<typeof usage>;
function day(parts: [tool: string, model: string, usage: Usage][], split = true) {
  const add = (into: Record<string, Usage>, key: string, part: Usage) => {
    const old = into[key] ?? usage(0, 0, 0, 0);
    if (!into[key]) old.tokens.reasoning = 0;
    into[key] = {
      tokens: Object.fromEntries(Object.entries(part.tokens).map(([kind, value]) => [kind, value + old.tokens[kind as keyof Usage['tokens']]])) as Usage['tokens'],
      costUsd: part.costUsd + old.costUsd,
    };
  };
  const total: Record<string, Usage> = {}, clients: Record<string, Usage> = {}, models: Record<string, Usage> = {};
  const clientModels: Record<string, Record<string, Usage>> = {};
  for (const [tool, model, part] of parts) {
    add(total, 'all', part);
    add(clients, tool, part);
    add(models, model, part);
    add(clientModels[tool] ??= {}, model, part);
  }
  return { ...total.all, clients, models, ...(split ? { clientModels } : {}) };
}

test('ダッシュボードで利用状況とノード構成を分析する', async ({ page }) => {
  test.setTimeout(90_000);
  const dataDir = mkdtempSync(join(tmpdir(), 'td-dashboard-e2e-'));
  const hub = await startHub();
  const server = await startServer(dataDir, 34181, shortIntervals);
  const today = todayKey(0);
  const yesterday = todayKey(-1);
  const iso = new Date().toISOString();
  const card = (name: string) => page.getByRole('group', { name: 'Period', exact: true }).getByRole('button', { name: new RegExp('^' + name) });
  const selected = page.getByRole('group', { name: 'Selected usage' });
  const panel = (name: string) => page.getByRole('region', { name, exact: true });
  const bars = page.getByRole('group', { name: 'Usage over time' }).getByRole('button');
  const selection = page.getByRole('group', { name: 'Selection' });
  const viewBy = (name: string) => page.getByRole('group', { name: 'View by' }).getByRole('button', { name }).click();

  try {
    await test.step('開始条件', async () => {
      await page.goto(server.url);
      await page.getByRole('link', { name: 'Connection' }).click();
      await page.getByRole('switch', { name: 'Usage upload', exact: true }).click();
      await page.getByRole('textbox', { name: 'Hub URL' }).fill(hub.url);
      await page.getByLabel('Send token', { exact: true }).fill('e2e-ingest');
      await page.getByLabel('Read token').fill('dash-read-token');
      await page.getByRole('button', { name: 'Save' }).click();
      await expect.poll(() => hub.streams()).toBe(1);

      const node = { schemaVersion: 1, timezone: 'Asia/Tokyo', updatedAt: iso, lastSeenAt: iso };
      hub.sendV1('snapshot', {
        hubId: 'home-ubuntu', host: { nodeName: 'ubuntu', hubName: 'Home Hub' },
        generatedAt: iso,
        nodes: [
          {
            ...node, nodeId: 'home-win-a', nodeName: 'Home Windows A',
            burnRate: { tokensPerMin: 1200, costUsdPerHour: 2.5, windowMinutes: 15, computedAt: iso },
            days: {
              // Recorded without clientModels. The first can be split in only one way, the second cannot be split.
              [yesterday]: day([['claude', 'claude-sonnet-5', usage(2, 1, 6, 0.65)], ['cursor', 'gpt-6', usage(1, 0, 0, 0.35)]], false),
              [todayKey(-40)]: day([['claude', 'gpt-6', usage(5, 0, 0, 4)], ['cursor', 'gpt-6', usage(5, 0, 0, 4)]], false),
              [today]: day([['claude', 'claude-sonnet-5', usage(1, 1, 18, 1)]]),
            },
          },
          {
            ...node, nodeId: 'work-win-b', nodeName: 'Work Windows B', via: ['lab', 'work-hub'], viaHosts: { 'work-hub': { nodeName: 'Work Hub' } },
            burnRate: { tokensPerMin: 800, costUsdPerHour: 1.5, windowMinutes: 15, computedAt: iso },
            days: { [today]: day([['codex', 'gpt-6', usage(40, 5, 55, 3)], ['codex', 'gpt-6-mini', usage(10, 0, 0, 0.5)]]) },
          },
        ],
        limits: {
          providers: [{
            provider: 'claude', accountLabel: 'user@example.com', planLabel: 'Max',
            windows: [{ kind: 'session', label: '5-hour', showMeter: true, remainingPercent: 78, usedPercent: 22 }],
          }],
        },
      });
    });

    await test.step('手順1', async () => {
      await page.getByRole('link', { name: 'Dashboard' }).click();
      await expect(page.getByRole('heading', { name: 'Dashboard', level: 2 })).toBeVisible();
      await expect(page.getByLabel('Live status')).toHaveText('2.0K tokens/min now · 2 of 2 devices online');
      await expect(card('Today')).toContainText('130M tokens $4.50');
      await expect(card('Today').getByTitle('130,000,000 tokens')).toBeVisible();
      await expect(card('30 days')).toHaveAttribute('aria-pressed', 'true');
      await expect(card('30 days')).toContainText('140M tokens $5.50');
      await expect(card('All time')).toContainText('150M tokens $13.50');
      await expect(selected).toContainText('140M tokens $5.50');
      await expect(bars).toHaveCount(30);
      await expect(panel('Usage').getByRole('row', { name: /Codex/ })).toContainText('110M');
      await expect(panel('Models')).toContainText('claude-sonnet-5');
      await expect(panel('Devices')).toContainText('Work Windows B');
      await expect(panel('Hubs')).toContainText('Home Hub · Direct');
      // Two hops still count once, under the last one.
      await expect(panel('Hubs')).toContainText('Work Hub');
      await expect(panel('Hubs')).not.toContainText('lab');
      await expect(panel('Token breakdown')).toContainText('Reasoning');
    });

    await test.step('手順2', async () => {
      await card('7 days').click();
      await expect(bars).toHaveCount(7);
      await bars.nth(5).hover();
      await expect(page.getByRole('tooltip')).toContainText('10.0M tokens');
      await expect(page.getByRole('tooltip')).toContainText('Claude');
      await bars.nth(5).click();
      await expect(selected).toContainText('10.0M tokens $1.00');
      await expect(selection).toContainText('Day');
      await bars.nth(5).click();
      await expect(selected).toContainText('140M tokens');
      // Drag over the last two days.
      await bars.nth(5).hover();
      await page.mouse.down();
      await bars.nth(6).hover();
      await page.mouse.up();
      await expect(page.locator('[aria-label="Usage over time"] [aria-pressed=true]')).toHaveCount(2);
      await card('Today').click();
      await expect(bars).toHaveCount(30);
      await expect(selected).toContainText('Today');
      await expect(panel('Usage')).toContainText('Far more than a usual day in this period. Codex added the most, +110M.');
      await page.getByRole('group', { name: 'Metric' }).getByRole('button', { name: 'Cost' }).click();
      await expect(selected).toContainText('$4.50 130M tokens');
      await card('Today').click();
      await expect(selected).toContainText('$5.50 140M tokens');
      // Keyboard: the last bar takes the focus, and the arrow moves to the day before.
      await bars.last().focus();
      await page.keyboard.press('ArrowLeft');
      await page.keyboard.press('Enter');
      await expect(selected).toContainText('$1.00 10.0M tokens');
      await card('30 days').click();
    });

    await test.step('手順3', async () => {
      await panel('Hubs').getByRole('button', { name: /Work Hub/ }).click();
      await expect(card('All time')).toContainText('$3.50 110M tokens');
      await expect(page.getByLabel('Live status')).toHaveText('800 tokens/min now · 1 of 1 device online');
      await expect(panel('Devices')).not.toContainText('Home Windows A');
      await expect(panel('Models')).not.toContainText('claude-sonnet-5');
      await panel('Hubs').getByRole('button', { name: /Home Hub/ }).click();
      await expect(card('All time')).toContainText('$10.00 40.0M tokens');
      await page.getByRole('button', { name: 'Remove Hub Home Hub · Direct' }).click();

      await viewBy('Devices');
      await panel('Usage').getByRole('row', { name: /Work Windows B/ }).click();
      await expect(selected).toContainText('$3.50 110M tokens');
      await expect(panel('Usage').getByRole('table')).toContainText('via lab → Work Hub');
      await panel('Usage').getByRole('row', { name: /Home Windows A/ }).click();
      await expect(selected).toContainText('$2.00 30.0M tokens');
      await page.getByRole('button', { name: 'Clear', exact: true }).click();

      // The only possible split of an older day is used. An ambiguous one is not guessed.
      await panel('Tools').getByRole('button', { name: /Cursor/ }).click();
      await viewBy('Models');
      await expect(panel('Usage').getByRole('row', { name: /gpt-6/ })).toContainText('$0.35');
      await card('90 days').click();
      await expect(panel('Usage').getByRole('row', { name: /Not split by model/ })).toContainText('$4.00');
      await panel('Usage').getByRole('button', { name: 'gpt-6', exact: true }).click();
      await expect(selected).toContainText('$0.35');
      await expect(panel('Usage')).toContainText('Up to $4.00 more may belong here.');
      await panel('Tools').getByRole('button', { name: /Codex/ }).click();
      await expect(selected).toContainText('$3.00 100M tokens');
    });

    await test.step('手順4', async () => {
      await page.getByRole('button', { name: 'Remove Model gpt-6' }).click();
      await expect(selected).toContainText('$3.50 110M tokens');
      await page.getByRole('link', { name: 'General' }).click();
      await page.getByRole('link', { name: 'Dashboard' }).click();
      await expect(page.getByRole('button', { name: 'Remove Tool Codex' })).toBeVisible();
      await page.getByRole('button', { name: 'Clear', exact: true }).click();
      await expect(selection).toContainText('All usage.');
      await expect(card('30 days')).toHaveAttribute('aria-pressed', 'true');
      await expect(selected).toContainText('$5.50 140M tokens');
      await expect(page.getByRole('group', { name: 'View by' }).getByRole('button', { name: 'Models' })).toHaveAttribute('aria-pressed', 'true');
    });

    await test.step('手順5', async () => {
      await panel('Devices').getByRole('button', { name: /Work Windows B/ }).click();
      const nextIso = new Date().toISOString();
      hub.sendV1('update', {
        hubId: 'home-ubuntu',
        generatedAt: nextIso,
        nodes: [{
          schemaVersion: 1, nodeId: 'work-win-b', nodeName: 'Work Windows B', via: ['lab', 'work-hub'], updatedAt: nextIso, lastSeenAt: nextIso,
          days: {
            [todayKey(-2)]: day([['codex', 'gpt-6', usage(20, 0, 0, 0.25)]]),
            [today]: day([['codex', 'gpt-6', usage(60, 5, 55, 4)], ['codex', 'gpt-6-mini', usage(10, 0, 0, 0.5)]]),
          },
        }],
        limits: { providers: [] },
      });
      await expect(card('Today')).toContainText('$4.50 130M tokens');
      await expect(selected).toContainText('$4.75 150M tokens');
      await page.getByRole('button', { name: 'Clear', exact: true }).click();
      await expect(card('Today')).toContainText('$5.50 150M tokens');
    });

    await test.step('受け入れ条件', async () => {
      const calendar = page.getByRole('group', { name: 'Daily activity' }).getByRole('button');
      await expect(calendar.and(page.locator('[data-level]'))).toHaveCount(4);
      // A day outside the period opens the 30 days around it.
      await calendar.and(page.locator('[data-level]')).first().click();
      await expect(selection).toContainText('Period');
      await expect(selected).toContainText('$8.00 10.0M tokens');
      await expect(bars).toHaveCount(30);
      await expect(panel('Usage').getByRole('row', { name: /gpt-6/ })).toContainText('100%');
      await page.getByRole('button', { name: 'Clear', exact: true }).click();
      const table = panel('Usage').getByRole('row');
      await panel('Usage').getByRole('button', { name: 'Tokens', exact: true }).click();
      await expect(table.nth(1)).toContainText('gpt-6');
      await panel('Usage').getByRole('button', { name: 'Cache hit' }).click();
      await expect(table.nth(1)).toContainText('claude-sonnet-5');
      await expect(table.nth(1)).toContainText('89%');
    });
  } finally {
    await server.stop();
    await hub.close();
    rmSync(dataDir, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
  }
});
