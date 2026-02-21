import { createFileRoute, notFound } from '@tanstack/react-router';
import { DocsLayout } from 'fumadocs-ui/layouts/docs';
import { createServerFn } from '@tanstack/react-start';
import { source } from '@/lib/source';
import browserCollections from 'fumadocs-mdx:collections/browser';
import {
  DocsBody,
  DocsDescription,
  DocsPage,
  DocsTitle,
} from 'fumadocs-ui/layouts/docs/page';
import defaultMdxComponents from 'fumadocs-ui/mdx';
import { Tab, Tabs } from 'fumadocs-ui/components/tabs';
import { Step, Steps } from 'fumadocs-ui/components/steps';
import { Accordion, Accordions } from 'fumadocs-ui/components/accordion';
import { File, Files, Folder } from 'fumadocs-ui/components/files';
import { TypeTable } from 'fumadocs-ui/components/type-table';
import { APIPlayground } from '@/components/api-playground';
import { APILayout, APIHeader, APIContent, APITryIt, APIRequest, APIResponse } from '@/components/api-layout';
import { Mermaid } from '@/components/mermaid';
import { baseOptions } from '@/lib/layout.shared';
import { useFumadocsLoader } from 'fumadocs-core/source/client';
import { Suspense } from 'react';
import { BookOpen, Code, Rocket, Terminal } from 'lucide-react';

export const Route = createFileRoute('/docs/$')({
  component: Page,
  loader: async ({ params }) => {
    const slugs = params._splat?.split('/') ?? [];
    const data = await serverLoader({ data: slugs });
    await clientLoader.preload(data.path);
    return data;
  },
});

const serverLoader = createServerFn({
  method: 'GET',
})
  .inputValidator((slugs: string[]) => slugs)
  .handler(async ({ data: slugs }) => {
    const page = source.getPage(slugs);
    if (!page) throw notFound();

    return {
      url: page.url,
      path: page.path,
      pageTree: await source.serializePageTree(source.getPageTree()),
    };
  });

const clientLoader = browserCollections.docs.createClientLoader({
  component(
    { toc, frontmatter, default: MDX },
    _props: {
      url: string;
      path: string;
    },
  ) {
    const isFull = frontmatter.full === true;

    return (
      <DocsPage
        {...(isFull
          ? { full: true, breadcrumb: { includeRoot: true } }
          : { toc, tableOfContent: { style: 'clerk' as const }, breadcrumb: { includeRoot: true } })}
      >
        {!isFull && <DocsTitle>{frontmatter.title}</DocsTitle>}
        {!isFull && <DocsDescription>{frontmatter.description}</DocsDescription>}
        <DocsBody>
          <MDX
            components={{
              ...defaultMdxComponents,
              Tabs,
              Tab,
              Steps,
              Step,
              Accordion,
              Accordions,
              File,
              Files,
              Folder,
              TypeTable,
              APIPlayground,
              APILayout,
              APIHeader,
              APIContent,
              APITryIt,
              APIRequest,
              APIResponse,
              Mermaid,
            }}
          />
        </DocsBody>
      </DocsPage>
    );
  },
});

function Page() {
  const data = useFumadocsLoader(Route.useLoaderData());

  return (
    <DocsLayout
      {...baseOptions()}
      tree={data.pageTree}
      sidebar={{
        tabs: {
          transform(option) {
            const icons: Record<string, React.ReactNode> = {
              '/docs/documentation': <BookOpen />,
              '/docs/deployment': <Rocket />,
              '/docs/api-reference': <Code />,
              '/docs/cli': <Terminal />,
            };
            return { ...option, icon: icons[option.url] ?? option.icon };
          },
        },
        defaultOpenLevel: 1,
        collapsible: true,
      }}
    >
      <Suspense>{clientLoader.useContent(data.path, data)}</Suspense>
    </DocsLayout>
  );
}
