import { createFileRoute } from '@tanstack/react-router';
import { Stack, Title } from '@mantine/core';
import { WidgetSettings } from '../usecases/configure-hub/ConfigureHub';

export const Route = createFileRoute('/desktop-widget')({
  component: () => <Stack gap="md"><Title order={2}>Desktop Widget</Title><WidgetSettings /></Stack>,
});
