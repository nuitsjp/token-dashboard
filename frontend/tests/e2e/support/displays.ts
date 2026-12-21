import { test, type Page } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { resolve } from 'node:path';

const models = { '3.5': 'turzx-35-reva', '9.2': 'turzx-92' };
let connected: string[] | undefined;

// Only the display worker enumerates USB devices. Enumeration errors fail the test.
export function requireDisplay(size: keyof typeof models) {
  connected ??= execFileSync('go', ['run', './scripts/connected-displays.go'], {
    cwd: resolve(import.meta.dirname, '../../../..'), encoding: 'utf8', windowsHide: true,
  }).split(/\r?\n/);
  test.skip(!connected.includes(models[size]), `TURZX ${size}インチが接続されていません`);
}

// Subscribe before navigating so the first display or catalog change cannot race the event connection.
export async function openDisplay(page: Page, url: string) {
  await Promise.all([
    page.waitForEvent('console', { predicate: message => message.text() === '[Wails] Event WebSocket connected' }),
    page.goto(url),
  ]);
}
