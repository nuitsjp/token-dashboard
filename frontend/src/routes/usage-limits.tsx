import { createFileRoute } from '@tanstack/react-router';
import { UsageLimitSelect } from '../usecases/show-usage/UsageLimitSelect';

export const Route = createFileRoute('/usage-limits')({
  component: UsageLimitSelect,
});
