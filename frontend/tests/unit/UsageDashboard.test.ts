import { describe, expect, it } from 'vitest';
import { totalVisibleTokens } from '../../src/usecases/analyze-usage/UsageDashboard';

describe('totalVisibleTokens', () => {
  it('includes unclassified historical tokens in the daily total', () => {
    expect(totalVisibleTokens({ reasoning: 7, input: 100, output: 20, cacheRead: 30, cacheWrite: 10, unclassified: 40 })).toBe(200);
  });

  it('excludes reasoning from the total when every token is classified', () => {
    expect(totalVisibleTokens({ reasoning: 7, input: 100, output: 20, cacheRead: 30, cacheWrite: 10 })).toBe(160);
  });
});
