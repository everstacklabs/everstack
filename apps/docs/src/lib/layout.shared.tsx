import type { BaseLayoutProps } from 'fumadocs-ui/layouts/shared';

export function baseOptions(): BaseLayoutProps {
  return {
    nav: {
      title: 'Everstack',
      transparentMode: 'top',
    },
    links: [
      {
        type: 'menu',
        text: 'Documentation',
        url: '/docs/getting-started',
        items: [
          {
            text: 'Getting Started',
            url: '/docs/getting-started',
            description: 'Install, configure, and run Everstack',
          },
          {
            text: 'SDKs',
            url: '/docs/sdks',
            description: 'TypeScript and other client libraries',
          },
          {
            text: 'Deployment',
            url: '/docs/deployment',
            description: 'Docker, Kubernetes, and database setup',
          },
          {
            text: 'API Reference',
            url: '/docs/api-reference',
            description: 'REST API documentation',
          },
          {
            text: 'CLI',
            url: '/docs/cli',
            description: 'Command-line interface reference',
          },
        ],
      },
    ],
    githubUrl: 'https://github.com/everstackhq/everstack',
  };
}
