import { createFileRoute } from "@tanstack/react-router";
import { useFumadocsLoader } from "fumadocs-core/source/client";
import { clientLoader, DocsRouteContent, serverLoader } from "./$";

export const Route = createFileRoute("/docs/documentation/$")({
  component: DocumentationPage,
  loader: async ({ params }) => {
    const slugs = ["documentation", ...(params._splat?.split("/") ?? [])];
    const data = await serverLoader({ data: slugs });
    await clientLoader.preload(data.path);
    return data;
  },
});

function DocumentationPage() {
  const data = useFumadocsLoader(Route.useLoaderData());
  return <DocsRouteContent data={data} />;
}
