import { createFileRoute } from '@tanstack/react-router';
import { TrayPopover } from '../usecases/tray-summary/TrayPopover';

export const Route = createFileRoute('/popover')({
  component: TrayPopover,
});
