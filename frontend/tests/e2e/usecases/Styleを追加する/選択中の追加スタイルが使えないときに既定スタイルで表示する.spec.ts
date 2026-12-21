import { test, expect } from '@playwright/test';
import { chmodSync, copyFileSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { requireDisplay } from '../../support/displays';
import { startHub } from '../../support/hub';
import { localHome } from '../../support/local';
import { startServer } from '../../support/server';
import { fetchRecordedFrames } from '../../support/shift';

const external = 'fallback-e2e';
const themes = resolve(import.meta.dirname, '../../../../../themes');
const template = 'template.svg.tmpl';
const cases = [
  { reason: 'loaded', port: 34161, id: 'gauges', label: 'Gauges', other: 'Bars',
    themeFolder: 'gauges', output: 'USB\\VID_1CBE&PID_0092\\E2E92', size: [1920, 462], format: 'jpeg' },
  { reason: 'rendered', port: 34162, id: 'gauges-35-landscape', label: 'Gauges 3.5" Landscape', other: 'Bars Landscape',
    themeFolder: 'services/gauges-35-landscape', output: 'USB\\VID_1A86&PID_5722&E2E\\USB35INCHIPSV2', size: [480, 320], format: 'rgb565' },
] as const;

function usage(totalTokens: number) {
  const period = { totalTokens, costUsd: 1, clients: { Codex: totalTokens } };
  return { periods: { today: period, month: period, allTime: period },
    limits: { providers: [{ provider: 'Codex', accountLabel: 'E2E', windows: [{ label: '5h', kind: 'session', remainingPercent: 40, showMeter: true }] }] } };
}

for (const scenario of cases) {
  test(`追加スタイルが使えない場合に既定スタイルで表示する (${scenario.reason})`, async ({ page }) => {
    requireDisplay(scenario.format === 'rgb565' ? '3.5' : '9.2');
    test.setTimeout(90_000);
    const dataDir = mkdtempSync(join(tmpdir(), 'turzx-style-fallback-e2e-'));
    const { home, env } = localHome();
    const hub = await startHub();
    const settingsFile = join(dataDir, 'settings.json');
    const dir = join(dataDir, 'styles', external);
    const manifestFile = join(dir, 'theme.json');
    const readSettings = () => JSON.parse(readFileSync(settingsFile, 'utf8')) as Record<string, unknown>;
    const liveFailure = scenario.reason === 'rendered';
    let server: Awaited<ReturnType<typeof startServer>> | undefined;
    let saved: ReturnType<typeof readSettings>;
    let manifestText: string;
    const style = page.locator('button.choose[aria-pressed="true"] strong');
    const preview = page.getByRole('img', { name: 'Display preview' });
    const warning = `The selected style could not be ${scenario.reason}. Switched to ${scenario.label}.`;
    const frames = async () => (await fetchRecordedFrames(server!.url)) ?? [];
    const hasFrame = (theme: string, tokens: string) => expect.poll(async () => (await frames()).some(frame =>
      frame.request.theme === theme && frame.request.data.tokens?.[0]?.tokensText === tokens &&
      !frame.error && frame.outputFormat === scenario.format && Boolean(frame.png && frame.device))).toBe(true);
    try {
      await test.step('分岐条件', async () => {
        writeFileSync(settingsFile, JSON.stringify({ source: 'Local', displayID: scenario.output, limitStyle: scenario.id, cycleSeconds: 37 }));
        server = await startServer(dataDir, scenario.port, env);
        await page.goto(server.url);
        await page.getByRole('link', { name: 'Connection', exact: true }).click();
        await page.getByRole('switch', { name: 'Usage upload', exact: true }).click();
        await page.getByLabel('Hub URL').fill(hub.url);
        await page.getByLabel('Send token', { exact: true }).fill('e2e-ingest');
        await page.getByLabel(/Read token/).fill('fallback-e2e-token');
        await page.getByRole('button', { name: 'Save', exact: true }).click();
        await expect(page.getByText('Saved.', { exact: true })).toBeVisible();
        await server.stop();
        await expect.poll(hub.streams).toBe(0);

        const source = join(themes, scenario.themeFolder);
        const definition = JSON.parse(readFileSync(join(source, 'theme.json'), 'utf8'));
        manifestText = JSON.stringify({ ...definition, id: external, name: 'Additional style', formatVersion: liveFailure ? 2 : 1 });
        mkdirSync(dir, { recursive: true });
        writeFileSync(manifestFile, manifestText);
        copyFileSync(join(source, 'style.css'), join(dir, 'style.css'));
        const svg = readFileSync(join(source, template), 'utf8');
        // The valid template draws normally until a specific Hub update exercises its failing branch.
        writeFileSync(join(dir, template), liveFailure
          ? '{{if .Available}}{{if eq (index .Tokens 0).TokensText "22,222"}}{{index .Tokens 999}}{{end}}{{end}}' + svg
          : svg);
        saved = { ...readSettings(), limitStyle: external };
        writeFileSync(settingsFile, JSON.stringify(saved));
      });
      await test.step('手順1', async () => {
        server = await startServer(dataDir, scenario.port, env);
        await page.goto(server.url);
        await expect.poll(hub.streams).toBe(1);
        hub.send('snapshot', usage(11_111));
        if (liveFailure) {
          await expect(style).toHaveText('Additional style');
          await hasFrame(external, '11,111');
          chmodSync(settingsFile, 0o444);
          try {
            hub.send('stats', usage(22_222));
            await expect(page.getByRole('alert')).toContainText('Could not switch to the default style.');
            expect(readSettings()).toEqual(saved);
            await expect(style).toHaveText('Additional style');
            const captured = await frames();
            expect(captured.some(frame => frame.request.theme === external && Boolean(frame.error))).toBe(true);
            expect(captured.some(frame => frame.request.theme === scenario.id)).toBe(false);
          } finally {
            chmodSync(settingsFile, 0o600);
          }
        }
        await expect.poll(() => readSettings().limitStyle).toBe(scenario.id);
      });
      await test.step('手順2', async () => {
        await expect(style).toHaveText(scenario.label.replace(' 3.5"', ''));
        await expect(page.getByRole('alert')).toContainText(warning);
        await hasFrame(scenario.id, liveFailure ? '22,222' : '11,111');
        await expect.poll(() => preview.evaluate((image: HTMLImageElement) => [image.naturalWidth, image.naturalHeight])).toEqual(scenario.size);
      });
      await test.step('手順3', async () => {
        hub.send('stats', usage(33_333));
        await hasFrame(scenario.id, '33,333');
        await server!.stop();
        await expect.poll(hub.streams).toBe(0);
        server = await startServer(dataDir, scenario.port, env);
        await page.goto(server.url);
        await expect.poll(hub.streams).toBe(1);
        hub.send('snapshot', usage(44_444));
        await expect(style).toHaveText(scenario.label.replace(' 3.5"', ''));
        await hasFrame(scenario.id, '44,444');
      });
      await test.step('受け入れ条件', async () => {
        expect(readSettings()).toEqual({ ...saved, limitStyle: scenario.id });
        expect(readFileSync(manifestFile, 'utf8')).toBe(manifestText);
        await page.getByRole('button', { name: scenario.other, exact: true }).click();
        await expect(style).toHaveText(scenario.other);
      });
    } finally {
      await server?.stop();
      await hub.close();
      rmSync(dataDir, { recursive: true, force: true, maxRetries: 5 });
      rmSync(home, { recursive: true, force: true, maxRetries: 5 });
    }
  });
}
