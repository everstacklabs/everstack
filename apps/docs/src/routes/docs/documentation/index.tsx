import { createFileRoute, redirect } from "@tanstack/react-router";

export const Route = createFileRoute("/docs/documentation/")({
  beforeLoad: () => {
    throw redirect({ to: "/docs/documentation/quickstart" });
  },
});
