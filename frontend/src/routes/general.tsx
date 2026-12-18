import { createFileRoute } from '@tanstack/react-router';
import { Stack, Title } from '@mantine/core';
import { BackgroundOperation } from '../usecases/configure-hub/BackgroundOperation';

export const Route = createFileRoute('/general')({
  component: () => <Stack gap="md"><Title order={2}>General</Title><BackgroundOperation /></Stack>,
});
