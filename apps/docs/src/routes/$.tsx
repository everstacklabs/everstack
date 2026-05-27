import { createFileRoute } from "@tanstack/react-router";
import { DocsLayout } from "fumadocs-ui/layouts/docs";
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
import { addMethodBadges } from "@/components/method-badge";
import {
  APILayout,
  APIHeader,
  APIContent,
  APITryIt,
  APIRequest,
  APIResponse,
} from "@/components/api-layout";
import { Mermaid } from "@/components/mermaid";
import * as ProviderIcons from "@/components/provider-icons";
import { source } from "@/lib/source";
import { baseOptions } from "@/lib/layout.shared";
import { BookOpen, Boxes, Code, Rocket, Terminal } from "lucide-react";
import { type ComponentType, useMemo } from "react";

export const Route = createFileRoute("/$")({
  component: Page,
});

const ROOT_INDEX_URLS = new Set([
  "/",
  "/getting-started",
  "/sdks",
  "/deployment",
  "/api-reference",
  "/cli",
]);

const mdxComponents = {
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
  ...ProviderIcons,
};

function Page() {
  const params = Route.useParams();
  const slugs = params._splat?.split("/").filter(Boolean) ?? [];

  const page = source.getPage(slugs);
  const tree = useMemo(() => addMethodBadges(source.getPageTree()), []);

  if (!page) {
    return (
      <DocsLayout {...baseOptions()} tree={tree}>
        <DocsPage>
          <DocsTitle>Page not found</DocsTitle>
        </DocsPage>
      </DocsLayout>
    );
  }

  const MDX = page.data.body as ComponentType<{
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    components?: Record<string, any>;
  }>;
  const isFull = (page.data as { full?: boolean }).full === true;
  const includeRoot = !ROOT_INDEX_URLS.has(page.url);

  return (
    <DocsLayout
      {...baseOptions()}
      tree={tree}
      sidebar={{
        tabs: {
          transform(option) {
            const iconClass =
              "w-6 h-6 mt-1.5 lg:w-4.5 lg:h-4.5 lg:mt-0.5";
            const icons: Record<string, React.ReactNode> = {
              "getting-started": <BookOpen className={iconClass} />,
              sdks: <Boxes className={iconClass} />,
              deployment: <Rocket className={iconClass} />,
              "api-reference": <Code className={iconClass} />,
              cli: <Terminal className={iconClass} />,
            };
            const segment = option.url.split("/").filter(Boolean).pop() ?? "";
            return { ...option, icon: icons[segment] ?? option.icon };
          },
        },
        defaultOpenLevel: 0,
        collapsible: true,
      }}
    >
      <DocsPage
        {...(isFull
          ? { full: true, breadcrumb: { includeRoot, includePage: true } }
          : {
              toc: page.data.toc as DocsPageProps["toc"],
              tableOfContent: { style: "clerk" as const },
              breadcrumb: { includeRoot, includePage: true },
            })}
      >
        {!isFull && <DocsTitle>{page.data.title as string}</DocsTitle>}
        {!isFull && (
          <DocsDescription>{page.data.description as string}</DocsDescription>
        )}
        <DocsBody>
          <MDX components={mdxComponents} />
        </DocsBody>
      </DocsPage>
    </DocsLayout>
  );
}

type DocsPageProps = Parameters<typeof DocsPage>[0];
