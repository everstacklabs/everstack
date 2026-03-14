import { createFileRoute } from '@tanstack/react-router';
import { useFumadocsLoader } from 'fumadocs-core/source/client';
import { clientLoader, DocsRouteContent, serverLoader } from './$';

export const Route = createFileRoute('/docs/')({
  component: DocsIndexPage,
  loader: async () => {
    const data = await serverLoader({ data: ['documentation'] });
    await clientLoader.preload(data.path);
    return data;
  },
});

function DocsIndexPage() {
  const data = useFumadocsLoader(Route.useLoaderData());
  return <DocsRouteContent data={data} />;
}
