import { createFileRoute, Outlet } from "@tanstack/react-router";

export const Route = createFileRoute("/docs/documentation")({
  component: DocumentationLayout,
});

function DocumentationLayout() {
  return <Outlet />;
}
