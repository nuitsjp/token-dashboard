import { createFileRoute } from '@tanstack/react-router';
import { ConnectionSettings } from '../usecases/configure-hub/ConfigureHub';
export const Route = createFileRoute('/connection')({ component: ConnectionSettings });
