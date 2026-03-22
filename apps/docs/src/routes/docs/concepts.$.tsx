import { createFileRoute, redirect } from "@tanstack/react-router";

export const Route = createFileRoute("/docs/concepts/$")({
  beforeLoad: ({ params }) => {
    throw redirect({ to: `/docs/documentation/${params._splat}` });
  },
});
