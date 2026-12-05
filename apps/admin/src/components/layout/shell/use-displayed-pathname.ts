import { useRouterState } from '@tanstack/react-router'

// Keep the frame and its toolbar on the displayed page while the router
// loads the next outlet. The URL changes before the lazy route commits.
export function useDisplayedPathname() {
  return useRouterState({
    select: ({ isLoading, location, resolvedLocation }) =>
      isLoading ? resolvedLocation?.pathname ?? location.pathname : location.pathname,
  })
}
