import { Accordion, Accordions } from "fumadocs-ui/components/accordion";
import { File, Files, Folder } from "fumadocs-ui/components/files";
import { Step, Steps } from "fumadocs-ui/components/steps";
import { Tab, Tabs } from "fumadocs-ui/components/tabs";
import { TypeTable } from "fumadocs-ui/components/type-table";
import { DocsLayout } from "fumadocs-ui/layouts/docs";
import {
  DocsBody,
  DocsDescription,
  DocsPage,
  DocsTitle,
} from "fumadocs-ui/layouts/docs/page";
import defaultMdxComponents from "fumadocs-ui/mdx";
import { BookOpen, Boxes, Code, Rocket, Terminal } from "lucide-react";
import type { MDXContent } from "mdx/types";
import { type ComponentProps, useMemo } from "react";
import {
  APIContent,
  APIHeader,
  APILayout,
  APIRequest,
  APIResponse,
  APITryIt,
} from "@/components/api-layout";
import { APIPlayground } from "@/components/api-playground";
import { Mermaid } from "@/components/mermaid";
import { addMethodBadges } from "@/components/method-badge";
import * as ProviderIcons from "@/components/provider-icons";
import { baseOptions } from "@/lib/layout.shared";
import { source } from "@/lib/source";

const ROOT_INDEX_URLS = new Set([
  "/",
  "/getting-started",
  "/sandboxes",
  "/platform",
  "/sdks",
  "/deployment",
  "/api-reference",
  "/cli",
]);

// Sandbox guides moved from /getting-started/sandboxes to /sandboxes.
// Keep in step with public/_redirects.
const SANDBOX_GUIDE_MOVES: Record<string, string> = {
  overview: "",
  "shell-and-files": "shell-and-ssh",
  networking: "network-policy",
  snapshots: "lifecycle",
  "computer-use": "desktop",
};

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

// Resolve legacy links before TanStack builds the href. A shared URL goes
// through Cloudflare's _redirects, but client-side navigation bypasses it.
function pageComponents(page: NonNullable<ReturnType<typeof source.getPage>>) {
  function resolve(href?: string) {
    if (!href) return href;
    // Resolve the pathname independently so a query or hash survives the alias.
    const [pathname] = href.split(/[?#]/, 1);
    const suffix = href.slice(pathname.length);
    // Pages are served at trailing-slash URLs. TanStack adds the slash to a
    // bare path, but not to one carrying a query or hash.
    const canonical = (path: string) =>
      suffix && path.startsWith("/") && !/(\/|\.\w+)$/.test(path)
        ? `${path}/${suffix}`
        : path + suffix;
    if (pathname.startsWith("./") && page.url.startsWith("/api-reference/")) {
      // The endpoint paths in older API indexes are relative to the MDX
      // file, not to the trailing-slash URL served for that file.
      const file = pathname.replace(/^(\.\/[\w/-]+)$/, "$1.mdx");
      const target = source.resolveHref(file, page);
      return target === file ? href : canonical(target);
    }
    const unprefixed = pathname.replace(
      /^\/docs(?=\/(?:api-reference|getting-started|deployment|cli|sdks)(?:\/|$)|\/?$)/,
      "",
    );
    const path = unprefixed.replace(/\/$/, "");
    const moved = path.match(/^\/getting-started\/sandboxes(?:\/([\w-]+))?$/);
    if (moved) {
      const slug = SANDBOX_GUIDE_MOVES[moved[1] ?? "overview"] ?? moved[1];
      return canonical(`/sandboxes${slug ? `/${slug}` : ""}`);
    }
    const match = /^\/getting-started\/([^/]+)$/.exec(path);
    if (match) {
      const first = match[1] === "vault" ? "provider-keys" : "overview";
      const target = source.getPage(["getting-started", match[1], first]);
      if (target) return canonical(target.url);
    }
    switch (path) {
      case "/getting-started/authentication":
        return canonical("/platform/sign-in");
      case "/getting-started/vault/api-keys":
        return canonical("/platform/api-keys");
      case "/sdks/client-libraries/typescript":
        return canonical("/sdks/typescript");
      case "/api-reference/sandbox/sandbox":
        return canonical("/api-reference/sandbox");
      default:
        if (unprefixed !== pathname) return canonical(unprefixed || "/");
        return pathname.startsWith("/") ? canonical(pathname) : href;
    }
  }
  return {
    ...mdxComponents,
    a: ({ href, ...props }: ComponentProps<"a">) => (
      <defaultMdxComponents.a href={resolve(href)} {...props} />
    ),
    Card: ({
      href,
      ...props
    }: ComponentProps<typeof defaultMdxComponents.Card>) => (
      <defaultMdxComponents.Card href={resolve(href)} {...props} />
    ),
  };
}

/**
 * Renders one docs page inside the shared layout.
 *
 * Shared by the `/$` splat route and the `/` index route, so that the docs
 * home can serve content/docs/index.mdx directly instead of redirecting to
 * /getting-started.
 */
export function DocsShell({ slugs }: { slugs: string[] }) {
  const page = source.getPage(slugs);
  const components = useMemo(() => page && pageComponents(page), [page]);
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

  const MDX = page.data.body as MDXContent;
  const isFull = (page.data as { full?: boolean }).full === true;
  const includeRoot = !ROOT_INDEX_URLS.has(page.url);

  return (
    <DocsLayout
      {...baseOptions()}
      tree={tree}
      sidebar={{
        tabs: {
          transform(option) {
            const iconClass = "w-6 h-6 mt-1.5 lg:w-4.5 lg:h-4.5 lg:mt-0.5";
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
          <MDX components={components} />
        </DocsBody>
      </DocsPage>
    </DocsLayout>
  );
}

type DocsPageProps = Parameters<typeof DocsPage>[0];
