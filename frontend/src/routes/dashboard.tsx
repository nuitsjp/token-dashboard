import { createFileRoute } from '@tanstack/react-router';
import { UsageDashboard } from '../usecases/analyze-usage/UsageDashboard';

export const Route = createFileRoute('/dashboard')({
  component: UsageDashboard,
});
