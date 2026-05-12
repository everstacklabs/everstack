import { createFileRoute, Link } from '@tanstack/react-router';
import { HomeLayout } from 'fumadocs-ui/layouts/home';
import { baseOptions } from '@/lib/layout.shared';

export const Route = createFileRoute('/')({
  component: Home,
});

function Home() {
  return (
    <HomeLayout {...baseOptions()}>
      <div className="flex flex-col flex-1 justify-center px-4 pb-12 text-center">
        <h1 className="font-semibold text-3xl mb-3">Everstack Documentation</h1>
        <p className="text-fd-muted-foreground text-base mb-8 max-w-lg mx-auto">
          The unified AI infrastructure platform. Build, deploy, and manage AI agents, LLM gateways, workflows, and more.
        </p>
        <Link
          to="/docs/$"
          params={{ _splat: "getting-started/quickstart" }}
          className="px-5 py-2.5 rounded-lg bg-fd-primary text-fd-primary-foreground font-medium text-sm mx-auto hover:opacity-90 transition-opacity"
        >
          Get Started
        </Link>
      </div>
    </HomeLayout>
  );
}
