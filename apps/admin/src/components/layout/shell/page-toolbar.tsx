/**
 * A page's own switcher (Saved / History, Active / Archived) belongs on the
 * same row as the page actions (search, filters, New). A page wraps it in
 * <PageToolbar>, and the shell draws it at the left of its actions row.
 *
 * Portals keep React context, so a TabsList moved this way still drives the
 * page's <Tabs>. Where the shell has no actions row (an agent's pages, the
 * Studio editor) the children render in place, as before.
 */
import {
  createContext,
  useContext,
  useLayoutEffect,
  useState,
  type ReactNode,
} from 'react'
import { createPortal } from 'react-dom'

type PageToolbarSlot = {
  /** The shell draws an actions row on this page. */
  available: boolean
  /** The node at the left of that row, once it is mounted. */
  target: HTMLElement | null
  /** Ask the shell to draw the row even when the route has no actions. */
  claim: () => () => void
}

const PageToolbarContext = createContext<PageToolbarSlot>({
  available: false,
  target: null,
  claim: () => () => {},
})

export const PageToolbarProvider = PageToolbarContext.Provider

/** Shell side: the slot's state, and whether a page has claimed it. */
export function usePageToolbarSlot(available: boolean) {
  const [target, setTarget] = useState<HTMLElement | null>(null)
  const [claims, setClaims] = useState(0)
  const slot: PageToolbarSlot = {
    available,
    target,
    claim: () => {
      setClaims((n) => n + 1)
      return () => setClaims((n) => n - 1)
    },
  }
  return { slot, claimed: available && claims > 0, setTarget }
}

export function PageToolbar({ children }: { children: ReactNode }) {
  const { available, target, claim } = useContext(PageToolbarContext)
  // `claim` is a fresh function each shell render; claiming once per mount
  // is what matters.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  useLayoutEffect(() => (available ? claim() : undefined), [available])
  if (!available) return <>{children}</>
  return target ? createPortal(children, target) : null
}
