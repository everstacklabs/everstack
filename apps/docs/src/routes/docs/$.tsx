import { createFileRoute, notFound } from "@tanstack/react-router";
import { DocsLayout } from "fumadocs-ui/layouts/docs";
import { createServerFn } from "@tanstack/react-start";
import { source } from "@/lib/source";
import browserCollections from "fumadocs-mdx:collections/browser";
import {
  DocsBody,
  DocsDescription,
  DocsPage,
  DocsTitle,
} from "fumadocs-ui/layouts/docs/page";
import defaultMdxComponents from "fumadocs-ui/mdx";
import { Tab, Tabs } from "fumadocs-ui/components/tabs";
import { Step, Steps } from "fumadocs-ui/components/steps";
import { Accordion, Accordions } from "fumadocs-ui/components/accordion";
import { File, Files, Folder } from "fumadocs-ui/components/files";
import { TypeTable } from "fumadocs-ui/components/type-table";
import { APIPlayground } from "@/components/api-playground";
import {
  APILayout,
  APIHeader,
  APIContent,
  APITryIt,
  APIRequest,
  APIResponse,
} from "@/components/api-layout";
import { Mermaid } from "@/components/mermaid";
import { baseOptions } from "@/lib/layout.shared";
import { useFumadocsLoader } from "fumadocs-core/source/client";
import { createContext, Suspense, use } from "react";
import { BookOpen, Boxes, Code, Rocket, Terminal } from "lucide-react";
import { SidebarItem } from "fumadocs-ui/components/sidebar/base";
import { usePathname } from "fumadocs-core/framework";
import type { Item as PageTreeItem } from "fumadocs-core/page-tree";

function isActive(href: string, pathname: string): boolean {
  const norm = (s: string) =>
    s.length > 1 && s.endsWith("/") ? s.slice(0, -1) : s;
  return norm(href) === norm(pathname);
}

function normalizeDocsUrl(url: string): string {
  if (url === "/docs/index") return "/docs";

  return url;
}

const ROOT_DOC_CANDIDATE_SLUGS = [["index"], []] as const;

function resolvePage(slugs: string[]) {
  const candidates =
    slugs.length === 0
      ? ROOT_DOC_CANDIDATE_SLUGS
      : [
          slugs,
          ...ROOT_DOC_CANDIDATE_SLUGS.filter(
            (candidate) => candidate.join("/") !== slugs.join("/"),
          ),
        ];


  return null;
}

const MethodMapContext = createContext<Record<string, string>>({});

const ITEM_CLASS = [
  "relative flex flex-row items-center gap-2 rounded py-1.5 text-start text-fd-muted-foreground [&_svg]:size-4 [&_svg]:shrink-0",
  "transition-colors hover:bg-fd-accent/50 hover:text-fd-accent-foreground/80 hover:transition-none border-none before:border-none",
  "data-[active=true]:bg-fd-primary/10 data-[active=true]:rounded data-[active=true]:font-medium data-[active=true]:text-fd-primary",
].join(" ");

function SidebarItemWithMethod({ item }: { item: PageTreeItem }) {
  const apiMethodByUrl = use(MethodMapContext);
  const pathname = usePathname();
  const url = normalizeDocsUrl(item.url);
  const method = apiMethodByUrl[url] ?? apiMethodByUrl[item.url];
  const active = isActive(url, pathname);
  return (
    <SidebarItem
      href={url}
      external={item.external}
      active={active}
      icon={item.icon}
      className={ITEM_CLASS}
    >
      {method ? (
        <span className="api-sidebar-item__content">
          <span className="api-sidebar-item__badge" data-method={method}>
            {method}
          </span>
          <span className="api-sidebar-item__label">{item.name}</span>
        </span>
      ) : (
        <span className="api-sidebar-item__content">
          <span className="api-sidebar-item__label">{item.name}</span>
        </span>
      )}
    </SidebarItem>
  );
}

export const Route = createFileRoute("/docs/$")({
  component: Page,
  loader: async ({ params }) => {
    const requestedSlugs = params._splat?.split("/") ?? [];
    const slugs = requestedSlugs.length === 0 ? ["index"] : requestedSlugs;
    const data = await serverLoader({ data: slugs });
    await clientLoader.preload(data.path);
    return data;
  },
});

export const serverLoader = createServerFn({
  method: "GET",
})
  .inputValidator((slugs: string[]) => slugs)
  .handler(async ({ data: slugs }) => {
    const page = resolvePage(slugs);
    if (!page) throw notFound();

    const apiMethodByUrl: Record<string, string> = {};
    const methodRegex =
      /method=["'](get|post|put|patch|delete|head|options)["']/i;
    const { readFile } = await import("node:fs/promises");
    const path = await import("node:path");
    const pages = source.getPages();

    await Promise.all(
      pages.map(async (docPage) => {
        if (!docPage.url.startsWith("/docs/api-reference")) return;
        const absolutePath = docPage.absolutePath;
        const fallbackPath = path.join(
          process.cwd(),
          "apps/docs/content/docs",
          docPage.path.replace(/^docs\//, ""),
        );
        const filePath = absolutePath ?? fallbackPath;
        try {
          const content = await readFile(filePath, "utf8");
          const match = methodRegex.exec(content);
          if (match) {
            apiMethodByUrl[docPage.url] = match[1].toUpperCase();
          }
        } catch {
          // ignore missing or unreadable files
        }
      }),
    );

    return {
      url: page.url,
      path: page.path,
      pageTree: await source.serializePageTree(source.getPageTree()),
      apiMethodByUrl,
    };
  });

export const clientLoader = browserCollections.docs.createClientLoader({
  component(
    { toc, frontmatter, default: MDX },
    props: {
      url: string;
      path: string;
    },
  ) {
    const isFull = frontmatter.full === true;
    // Root section index pages would show "SectionName > SectionName" with
    // includeRoot=true because the root node title matches the page title.
    // For these pages, hide the root breadcrumb. For all other pages, show it
    // so we get "Documentation > Quickstart", "SDKs > TypeScript", etc.
    const rootIndexUrls = [
      "/docs",
      "/docs/index",
      "/docs/getting-started",
      "/docs/sdks",
      "/docs/deployment",
      "/docs/api-reference",
      "/docs/cli",
    ];
    const isRootIndex = rootIndexUrls.includes(props.url);
    const includeRoot = !isRootIndex;

    return (
      <DocsPage
        {...(isFull
          ? { full: true, breadcrumb: { includeRoot, includePage: true } }
          : {
              toc,
              tableOfContent: { style: "clerk" as const },
              breadcrumb: { includeRoot, includePage: true },
            })}
      >
        {!isFull && <DocsTitle>{frontmatter.title}</DocsTitle>}
        {!isFull && (
          <DocsDescription>{frontmatter.description}</DocsDescription>
        )}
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

export function DocsRouteContent({ data }: { data: any }) {
  const apiMethodByUrl = data.apiMethodByUrl ?? {};

  return (
    <MethodMapContext value={apiMethodByUrl}>
      <DocsLayout
        {...baseOptions()}
        tree={data.pageTree}
        sidebar={{
          tabs: {
            transform(option) {
              const url = normalizeDocsUrl(option.url);
              const icons: Record<string, React.ReactNode> = {
                "/docs": (
                  <BookOpen className="w-6 h-6 mt-1.5 lg:w-4.5 lg:h-4.5 lg:mt-0.5" />
                ),
                "/docs/getting-started": (
                  <BookOpen className="w-6 h-6 mt-1.5 lg:w-4.5 lg:h-4.5 lg:mt-0.5" />
                ),
                "/docs/sdks": (
                  <Boxes className="w-6 h-6 mt-1.5 lg:w-4.5 lg:h-4.5 lg:mt-0.5" />
                ),
                "/docs/deployment": (
                  <Rocket className="w-6 h-6 mt-1.5 lg:w-4.5 lg:h-4.5 lg:mt-0.5" />
                ),
                "/docs/api-reference": (
                  <Code className="w-6 h-6 mt-1.5 lg:w-4.5 lg:h-4.5 lg:mt-0.5" />
                ),
                "/docs/cli": (
                  <Terminal className="w-6 h-6 mt-1.5 lg:w-4.5 lg:h-4.5 lg:mt-0.5" />
                ),
              };
              return { ...option, url, icon: icons[url] ?? option.icon };
            },
          },
          components: {
            Item: SidebarItemWithMethod,
          },
          defaultOpenLevel: 0,
          collapsible: true,
        }}
      >
        <Suspense>{clientLoader.useContent(data.path, data)}</Suspense>
      </DocsLayout>
    </MethodMapContext>
  );
}

function Page() {
  const data = useFumadocsLoader(Route.useLoaderData());
  return <DocsRouteContent data={data} />;
}
