import type { BaseLayoutProps } from "fumadocs-ui/layouts/shared";

export function baseOptions(): BaseLayoutProps {
  return {
    nav: {
      title: (
        <>
          <span role="img" aria-label="Everstack" className="inline-grid h-7 shrink-0">
            <img
              src={`${import.meta.env.BASE_URL}everstack-mark-dark.png`}
              alt=""
              aria-hidden="true"
              className="col-start-1 row-start-1 h-full w-auto dark:hidden"
            />
            <img
              src={`${import.meta.env.BASE_URL}everstack-mark-light.png`}
              alt=""
              aria-hidden="true"
              className="col-start-1 row-start-1 hidden h-full w-auto dark:block"
            />
          </span>
          <span>Everstack</span>
        </>
      ),
      transparentMode: "top",
    },
    githubUrl: "https://github.com/everstackhq/everstack",
  };
}
