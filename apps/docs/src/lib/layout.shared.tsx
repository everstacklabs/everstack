import type { BaseLayoutProps } from 'fumadocs-ui/layouts/shared';

export function baseOptions(): BaseLayoutProps {
  return {
    nav: {
      title: (
        <>
          <img
            src={import.meta.env.BASE_URL + 'everstack-logo-small.svg'}
            alt="Everstack"
            className="h-7 w-7 shrink-0"
          />
          <span>Everstack</span>
        </>
      ),
      transparentMode: 'top',
    },
    githubUrl: 'https://github.com/everstackhq/everstack',
  };
}
