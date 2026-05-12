import type { BaseLayoutProps } from 'fumadocs-ui/layouts/shared';

export function baseOptions(): BaseLayoutProps {
  return {
    nav: {
      title: (
        <>
          <img
            src={import.meta.env.BASE_URL + 'everstack-logo.svg'}
            alt=""
            className="h-5 w-5"
          />
          <span>Everstack</span>
        </>
      ),
      transparentMode: 'top',
    },
    githubUrl: 'https://github.com/everstackhq/everstack',
  };
}
