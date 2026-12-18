import { createRouter as createTanStackRouter } from "@tanstack/react-router";
import { NotFound } from "@/components/not-found";
import { routeTree } from "./routeTree.gen";

export function getRouter() {
  return createTanStackRouter({
    routeTree,
    // Keep client-side URLs (including copied heading links) on the static
    // asset URL. The slashless form requires an extra redirect to unfurl.
    trailingSlash: "always",
    defaultPreload: "viewport",
    scrollRestoration: false,
    defaultNotFoundComponent: NotFound,
  });
}
