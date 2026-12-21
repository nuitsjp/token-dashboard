import { beforeEach, expect, test, vi } from 'vitest';

const { enumerate, skip } = vi.hoisted(() => ({ enumerate: vi.fn(), skip: vi.fn() }));
vi.mock('node:child_process', () => ({ execFileSync: enumerate, default: { execFileSync: enumerate } }));
vi.mock('@playwright/test', () => ({ test: { skip } }));

beforeEach(() => {
  vi.resetModules();
  vi.clearAllMocks();
});

test.each([
  ['', true, true],
  ['turzx-35-reva\r\n', false, true],
  ['turzx-92\n', true, false],
  ['turzx-92\nturzx-35-reva\n', false, false],
] as const)('接続機種 %j に応じて対象の表示テストだけを実行する', async (devices, skipSmall, skipLarge) => {
  enumerate.mockReturnValue(devices);
  const { requireDisplay } = await import('../e2e/support/displays');
  requireDisplay('3.5');
  requireDisplay('9.2');
  expect(skip.mock.calls.map(([condition]) => condition)).toEqual([skipSmall, skipLarge]);
  expect(enumerate).toHaveBeenCalledTimes(1);
});

test('機器列挙の失敗を未接続として扱わない', async () => {
  enumerate.mockImplementation(() => { throw new Error('USB enumeration failed'); });
  const { requireDisplay } = await import('../e2e/support/displays');
  expect(() => requireDisplay('9.2')).toThrow('USB enumeration failed');
  expect(skip).not.toHaveBeenCalled();
});
