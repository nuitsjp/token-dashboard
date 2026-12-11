import { createFileRoute } from '@tanstack/react-router';
import { DesktopWidget } from '../usecases/desktop-widget/DesktopWidget';

export const Route = createFileRoute('/widget')({
  component: DesktopWidget,
});
