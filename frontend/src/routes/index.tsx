import { createFileRoute } from '@tanstack/react-router';
import { DisplayEditor } from '../usecases/configure-hub/DisplayEditor';

export const Route = createFileRoute('/')({ component: DisplayEditor });
