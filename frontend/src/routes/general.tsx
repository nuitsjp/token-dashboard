import { createFileRoute } from '@tanstack/react-router';
import { Stack, Title } from '@mantine/core';
import { BackgroundOperation } from '../usecases/configure-hub/BackgroundOperation';
import { WidgetLimits } from '../usecases/desktop-widget/WidgetLimits';

export const Route = createFileRoute('/general')({
  component: () => (
    <Stack gap="md" flex={1} bg="dark.6" pt="md">
      <Title order={2} px="md">General</Title>
      <BackgroundOperation />
      <WidgetLimits />
    </Stack>
  ),
});
