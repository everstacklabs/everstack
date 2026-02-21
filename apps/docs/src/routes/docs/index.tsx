import { createFileRoute, redirect } from '@tanstack/react-router';

export const Route = createFileRoute('/docs/')({
  beforeLoad: () => {
    // @ts-ignore
    throw redirect({ to: '/docs/documentation' });
  },
});
