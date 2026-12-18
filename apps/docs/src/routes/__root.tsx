import {
  createRootRoute,
  HeadContent,
  Link,
  Outlet,
  Scripts,
  useRouterState,
} from "@tanstack/react-router";
import { RootProvider } from "fumadocs-ui/provider/tanstack";
import * as React from "react";
import appCss from "@/styles/app.css?url";

export const Route = createRootRoute({
  head: () => ({
    meta: [
      {
        charSet: "utf-8",
      },
      {
        name: "viewport",
        content: "width=device-width, initial-scale=1",
      },
      {
        title: "Everstack Documentation",
      },
    ],
    links: [{ rel: "stylesheet", href: appCss }],
  }),
  component: RootComponent,
});

// Fumadocs sends the entire href as TanStack's pathname. Keep fragments,
// query strings and static files out of its trailing-slash normalization.
function DocsLink({
  href,
  prefetch = true,
  ...props
}: React.ComponentProps<"a"> & { prefetch?: boolean }) {
  if (!href || /[?#]|\.[\w-]+$/.test(href)) {
    return <a href={href} {...props} />;
  }
  return <Link to={href} preload={prefetch ? "intent" : false} {...props} />;
}

function ScrollToSection() {
  const location = useRouterState({ select: (state) => state.location });
  // A shared hash is handled by the browser and router. Some clients keep
  // only the query string, so also accept a heading ID in the search params.
  React.useEffect(() => {
    if (location.hash) return;
    const id = new URLSearchParams(location.searchStr).get("id");
    const target = id && document.getElementById(id);
    if (target) target.scrollIntoView();
    else window.scrollTo(0, 0);
  }, [location]);
  return null;
}

function RootComponent() {
  return (
    <RootDocument>
      <ScrollToSection />
      <Outlet />
    </RootDocument>
  );
}

function RootDocument({ children }: { children: React.ReactNode }) {
  return (
    <html lang="en" suppressHydrationWarning>
      <head>
        <HeadContent />
      </head>
      <body className="flex flex-col min-h-screen">
        <RootProvider components={{ Link: DocsLink }}>{children}</RootProvider>
        <Scripts />
      </body>
    </html>
  );
}
