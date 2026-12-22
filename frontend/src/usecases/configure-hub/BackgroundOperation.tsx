import { Badge, Card, Group, Radio, Stack, Text, Title } from '@mantine/core';
import { useQuery } from '@tanstack/react-query';
import { backgroundState, useSwitchBackground } from '../../features/application/queries';
import { ErrorNotice } from '../../shared/ErrorNotice';

export function BackgroundOperation() {
  const current = useQuery(backgroundState());
  const change = useSwitchBackground();
  if (!current.data?.mode && !current.error) return null;

  const busy = change.isPending || current.data?.status === 'switching';
  const error = current.error ?? change.error;
  const running = current.data?.status === 'running';
  const status = busy ? 'Switching...' : error || current.data?.status === 'error' ? 'Error' : running ? 'Running' : 'Stopped';
  const mode = change.isPending ? change.variables : current.data?.mode;

  return <Card component="section" aria-label="Background operation" radius={0} bg="transparent" padding="md">
    <Stack gap="sm">
      <Group justify="space-between" gap="xs">
        <Title order={4} id="background-heading">Background operation</Title>
        <Badge role="status" variant="light" tt="none" color={busy ? 'violet' : error || !running ? 'red' : 'teal'}>
          {status}
        </Badge>
      </Group>
      <Radio.Group aria-labelledby="background-heading" value={mode ?? ''} onChange={value => change.mutate(value)}>
        <Stack gap="sm">
          <Radio value="tray" label="System tray" disabled={busy || !current.data}
            description="Start when you sign in to Windows." />
          <Radio value="service" label="Windows service" disabled={busy || !current.data}
            description="Start with Windows and keep running when you sign out. Requires administrator privileges." />
        </Stack>
      </Radio.Group>
      <ErrorNotice error={error} />
      {!busy && current.data?.detail && <Text role="alert" c="red" size="sm">{current.data.detail}</Text>}
    </Stack>
  </Card>;
}
