import { createFileRoute, redirect } from "@tanstack/react-router";

export const Route = createFileRoute("/docs/getting-started/$")({
  beforeLoad: ({ params }) => {
    throw redirect({ to: `/docs/documentation/${params._splat}` });
  },
});
