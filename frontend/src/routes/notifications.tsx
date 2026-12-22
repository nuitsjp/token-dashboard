import { createFileRoute } from '@tanstack/react-router';
import { Stack, Title } from '@mantine/core';
import { NotificationSettings } from '../usecases/configure-hub/ConfigureHub';

export const Route = createFileRoute('/notifications')({
  component: () => <Stack gap="md" flex={1} bg="dark.6" pt="md"><Title order={2} px="md">Notifications</Title><NotificationSettings /></Stack>,
});
