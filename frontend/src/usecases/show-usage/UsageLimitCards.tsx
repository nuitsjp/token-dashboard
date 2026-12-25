import { Text } from '@mantine/core';
import type { LimitContract } from '@bindings/token-monitor-turzx/internal/display/models';
import { SwitchButton } from '../../shared/SwitchButton';
import styles from './UsageLimitSelect.module.css';

// The bar colours follow the colours of the drawn image: below 25% is bad, up to 40% is a warning.
const level = (percent: number) => (percent < 25 ? 'bad' : percent <= 40 ? 'warn' : 'ok');

export function UsageLimitCards({
  contracts,
  serviceLayout,
  onShown,
  disabled,
}: {
  contracts: LimitContract[];
  serviceLayout: boolean;
  onShown: (change: { keys: string[]; shown: boolean }) => void;
  disabled?: boolean;
}) {
  return (
    <div className={styles.grid}>
      {contracts.map((contract) => {
        const windows = contract.windows ?? [];
        const shown = windows.filter((w) => w.shown).length;
        const state = shown === 0 ? 'none' : shown === windows.length ? 'all' : 'some';
        const label = `${contract.provider} ${contract.plan}`;
        return (
          <div key={windows[0].key} className={styles.card} data-state={state}>
            <div className={styles.head}>
              <div className={styles.title}>
                <Text fw={600} size="sm">
                  {contract.provider}
                </Text>
                <Text size="xs" c="dimmed">
                  {contract.plan}
                </Text>
                {contract.accountLabels && contract.accountLabels.length > 1 && (
                  <Text size="xs" c="dimmed">
                    {contract.accountLabels.join(' / ')}
                  </Text>
                )}
              </div>
              {!serviceLayout && (
                <SwitchButton
                  role="checkbox"
                  label={label}
                  disabled={disabled}
                  checked={state === 'all' ? 'true' : state === 'some' ? 'mixed' : 'false'}
                  onClick={() => onShown({ keys: windows.map((w) => w.key), shown: state !== 'all' })}
                />
              )}
            </div>
            <div className={styles.chips}>
              {windows.map((w) => (
                <button
                  key={w.key}
                  type="button"
                  role="checkbox"
                  aria-label={`${label} ${w.name}`}
                  disabled={disabled}
                  aria-checked={w.shown}
                  className={styles.chip}
                  onClick={() => onShown({ keys: [w.key], shown: !w.shown })}
                >
                  <span className={styles.dot} />
                  <Text span size="sm">
                    {w.name}
                  </Text>
                  <Text span size="xs" c="dimmed">
                    {w.remainingPercent === null ? '—' : `${Math.round(w.remainingPercent)}%`}
                  </Text>
                  <span className={styles.track}>
                    <i
                      className={styles.fill}
                      data-level={w.remainingPercent === null ? 'ok' : level(w.remainingPercent)}
                      style={{ width: `${Math.min(Math.max(w.remainingPercent ?? 0, 0), 100)}%` }}
                    />
                  </span>
                </button>
              ))}
            </div>
          </div>
        );
      })}
    </div>
  );
}
