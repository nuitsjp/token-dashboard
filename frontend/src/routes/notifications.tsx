import { createFileRoute } from '@tanstack/react-router';
import { Stack, Title } from '@mantine/core';
import { NotificationSettings } from '../usecases/configure-hub/ConfigureHub';

export const Route = createFileRoute('/notifications')({
  component: () => <Stack gap="md"><Title order={2}>Notifications</Title><NotificationSettings /></Stack>,
});
