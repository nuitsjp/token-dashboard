import { ActionIcon, Group, Text } from '@mantine/core';
import { useCheckUpdates } from '../../features/updates/queries';

export function CheckUpdates({ version }: { version: string }) {
  const check = useCheckUpdates();
  const result = check.isPending ? 'Checking for updates...'
    : check.isError ? 'Could not check for updates.'
    : check.data && (check.data.available ? `Version ${check.data.version} is ready.` : 'Up to date.');
  return <div>
    <Group justify="space-between" gap={4} wrap="nowrap">
      <Text size="xs" c="dimmed">Version {version}</Text>
      <ActionIcon variant="subtle" color="gray" size="sm" aria-label="Check for updates" title="Check for updates"
        loading={check.isPending} onClick={() => check.mutate()}>
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden>
          <path d="M21 12a9 9 0 1 1-2.64-6.36L21 8M21 3v5h-5" />
        </svg>
      </ActionIcon>
    </Group>
    {/* The line is always present so the version above does not move when a result appears. */}
    <Text size="xs" c={check.isError ? 'yellow' : 'dimmed'} role="status" mt={4} truncate title={result || undefined}>{result || '\u00a0'}</Text>
  </div>;
}
