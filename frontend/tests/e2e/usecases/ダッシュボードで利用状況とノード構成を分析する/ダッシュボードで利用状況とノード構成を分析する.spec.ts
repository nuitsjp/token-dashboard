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

test('ダッシュボードで利用状況とノード構成を分析する', async ({ page }) => {
  test.setTimeout(90_000);
  const dataDir = mkdtempSync(join(tmpdir(), 'td-dashboard-e2e-'));
  const hub = await startHub();
  const server = await startServer(dataDir, 34181, shortIntervals);
  const today = todayKey(0);
  const yesterday = todayKey(-1);
  const iso = new Date().toISOString();

  try {
    await test.step('開始条件', async () => {
      await page.goto(server.url);
      await page.getByRole('link', { name: 'Connection' }).click();
      await page.getByRole('switch', { name: 'Usage upload', exact: true }).click();
      await page.getByRole('textbox', { name: 'Hub URL' }).fill(hub.url);
      await page.getByLabel('Send token', { exact: true }).fill('e2e-ingest');
      await page.getByLabel('Read token').fill('dash-read-token');
      await page.getByRole('button', { name: 'Save' }).click();
      await expect(page.getByText('Saved.')).toBeVisible();
      await expect.poll(() => hub.streams()).toBe(1);

      hub.sendV1('snapshot', {
        hubId: 'home-ubuntu',
        generatedAt: iso,
        nodes: [
          {
            schemaVersion: 1,
            nodeId: 'home-win-a',
            nodeName: 'Home Windows A',
            timezone: 'Asia/Tokyo',
            updatedAt: iso,
            lastSeenAt: iso,
            burnRate: { tokensPerMin: 1200, costUsdPerHour: 2.5, windowMinutes: 15, computedAt: iso },
            days: {
              [yesterday]: {
                tokens: { input: 2000, output: 400, cacheRead: 6000, cacheWrite: 100, reasoning: 50 },
                costUsd: 0.65,
                clients: { claude: { tokens: { input: 2000, output: 400, cacheRead: 6000, cacheWrite: 100, reasoning: 50 }, costUsd: 0.65 } },
                models: { 'claude-sonnet-4-5': { tokens: { input: 2000, output: 400, cacheRead: 6000, cacheWrite: 100, reasoning: 50 }, costUsd: 0.65 } },
              },
              [today]: {
                tokens: { input: 1000, output: 200, cacheRead: 3000, cacheWrite: 0, reasoning: 0 },
                costUsd: 0.35,
                clients: { claude: { tokens: { input: 1000, output: 200, cacheRead: 3000, cacheWrite: 0, reasoning: 0 }, costUsd: 0.35 } },
                models: { 'claude-sonnet-4-5': { tokens: { input: 1000, output: 200, cacheRead: 3000, cacheWrite: 0, reasoning: 0 }, costUsd: 0.35 } },
              },
            },
          },
          {
            schemaVersion: 1,
            nodeId: 'work-win-b',
            nodeName: 'Work Windows B',
            timezone: 'Asia/Tokyo',
            via: ['work-hub'],
            updatedAt: iso,
            lastSeenAt: iso,
            burnRate: { tokensPerMin: 800, costUsdPerHour: 1.5, windowMinutes: 15, computedAt: iso },
            days: {
              [today]: {
                tokens: { input: 4000, output: 500, cacheRead: 1000, cacheWrite: 0, reasoning: 100 },
                costUsd: 1.15,
                clients: { codex: { tokens: { input: 4000, output: 500, cacheRead: 1000, cacheWrite: 0, reasoning: 100 }, costUsd: 1.15 } },
                models: { 'gpt-5': { tokens: { input: 4000, output: 500, cacheRead: 1000, cacheWrite: 0, reasoning: 100 }, costUsd: 1.15 } },
              },
            },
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
      await expect(page.getByLabel('Today usage')).toContainText('$1.50');
      await expect(page.getByLabel('All-time usage')).toContainText('18.2K tokens');
      await expect(page.getByLabel('All-time usage')).toContainText('$2.15');
      await expect(page.getByLabel('Burn rate')).toContainText('2.0K/min');
      await expect(page.getByLabel('Cache and nodes')).toContainText('Nodes online: 2 / 2');
      await expect(page.getByLabel('Nodes topology')).toContainText('Home Windows A');
      await expect(page.getByLabel('Nodes topology')).toContainText('Work Windows B');
      await expect(page.getByLabel('Nodes topology')).toContainText('work-hub');
      await expect(page.getByLabel('Models breakdown')).toContainText('claude-sonnet-4-5');
      await expect(page.getByLabel('Models breakdown')).toContainText('gpt-5');
      await expect(page.getByLabel('Usage limits overview')).toContainText('78% left');
      await expect(page.getByLabel('Daily activity cells').getByRole('listitem')).toHaveCount(2);
    });

    await test.step('手順2', async () => {
      const summary = page.getByLabel('All-time usage');
      const limits = page.getByLabel('Usage limits overview');
      const models = page.getByLabel('Models breakdown');
      await page.getByRole('button', { name: 'Hubs', exact: true }).click();
      await expect(page.getByLabel('Nodes topology')).toContainText('home-ubuntu · Direct');
      await page.getByRole('button', { name: 'Analyze hub work-hub' }).click();
      await expect(summary).toContainText('$1.15');
      await expect(page.getByLabel('Burn rate')).toContainText('800/min');
      await expect(page.getByLabel('Nodes topology')).not.toContainText('Home Windows A');
      await expect(models).not.toContainText('claude-sonnet-4-5');
      await expect(limits).toContainText('No usage limits reported.');
      await page.getByRole('textbox', { name: 'Filter by hub' }).click();
      await page.getByRole('option', { name: 'home-ubuntu · Direct' }).click();
      await expect(summary).toContainText('$1.00');
      await expect(models).not.toContainText('gpt-5');
      await expect(page.getByLabel('Tools breakdown')).toContainText('claude');
      await page.getByRole('button', { name: 'Clear filters' }).click();
      await page.getByRole('button', { name: 'Analyze device work-win-b' }).click();
      await expect(summary).toContainText('5.5K tokens');
      await page.getByRole('textbox', { name: 'Filter by device' }).click();
      await page.getByRole('option', { name: /Home Windows A/ }).click();
      await expect(summary).toContainText('12.7K tokens');
      await page.getByRole('button', { name: 'Clear filters' }).click();
      await expect(summary).toContainText('$2.15');
      await page.getByRole('button', { name: '7d', exact: true }).click();
      await expect(page.getByRole('group', { name: 'Daily trend' }).getByRole('img')).toHaveCount(7);
      await page.getByRole('button', { name: 'Cost', exact: true }).click();
      await expect(page.getByLabel('Activity', { exact: true })).toContainText('$2.15');
      await page.getByRole('textbox', { name: 'Filter by tool' }).click();
      await page.getByRole('option', { name: 'codex' }).click();
      await expect(page.getByLabel('Activity', { exact: true })).toContainText('$1.15');
      await expect(page.getByLabel('Daily activity cells').getByRole('listitem')).toHaveCount(2);
      await page.locator(`[data-date="${today}"]`).hover();
      await expect(page.getByRole('tooltip')).toContainText('5.5K tokens');
    });

    await test.step('手順3', async () => {
      await page.getByRole('button', { name: 'Analyze device work-win-b' }).click();
      await expect(page.getByLabel('All-time usage')).toContainText('$1.15');
      const twoDaysAgo = todayKey(-2);
      const nextIso = new Date().toISOString();
      hub.sendV1('update', {
        hubId: 'home-ubuntu',
        generatedAt: nextIso,
        nodes: [{
          schemaVersion: 1,
          nodeId: 'work-win-b',
          nodeName: 'Work Windows B',
          via: ['work-hub'],
          updatedAt: nextIso,
          lastSeenAt: nextIso,
          days: {
            [twoDaysAgo]: {
              tokens: { input: 500, output: 50, cacheRead: 0, cacheWrite: 0, reasoning: 0 },
              costUsd: 0.25,
              clients: { codex: { tokens: { input: 500, output: 50, cacheRead: 0, cacheWrite: 0, reasoning: 0 }, costUsd: 0.25 } },
              models: { 'gpt-5': { tokens: { input: 500, output: 50, cacheRead: 0, cacheWrite: 0, reasoning: 0 }, costUsd: 0.25 } },
            },
            [today]: {
              tokens: { input: 6000, output: 500, cacheRead: 1000, cacheWrite: 0, reasoning: 100 },
              costUsd: 2.15,
              clients: { codex: { tokens: { input: 6000, output: 500, cacheRead: 1000, cacheWrite: 0, reasoning: 100 }, costUsd: 2.15 } },
              models: { 'gpt-5': { tokens: { input: 6000, output: 500, cacheRead: 1000, cacheWrite: 0, reasoning: 100 }, costUsd: 2.15 } },
            },
          },
        }],
        limits: {
          providers: [{
            provider: 'claude', accountLabel: 'user@example.com', planLabel: 'Max',
            windows: [{ kind: 'session', label: '5-hour', showMeter: true, remainingPercent: 78, usedPercent: 22 }],
          }],
        },
      });
      await expect(page.getByLabel('Today usage')).toContainText('$2.15');
      await expect(page.getByLabel('All-time usage')).toContainText('$2.40');
      await page.getByRole('button', { name: 'Clear filters' }).click();
      await expect(page.getByLabel('Today usage')).toContainText('$2.50');
      await expect(page.getByLabel('Daily activity cells').getByRole('listitem')).toHaveCount(3);
    });

    await test.step('受け入れ条件', async () => {
      await expect(page.getByLabel('Nodes topology')).toContainText('online');
      await expect(page.getByLabel('Models breakdown')).toContainText('$2.40');
    });
  } finally {
    await server.stop();
    await hub.close();
    rmSync(dataDir, { recursive: true, force: true, maxRetries: 10, retryDelay: 100 });
  }
});
