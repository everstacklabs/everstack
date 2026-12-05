/**
 * A page's own controls at the right end of the product tabs (Logs: the
 * timeline toggle, live switch, time range and view tools), so the page
 * needs no band of its own above its content.
 *
 * Works like PageToolbar: the page wraps its controls in <PageTabsTrailing>
 * and the shell portals them into the tab row. Portals keep React context.
 * Where the shell draws no product tabs (an agent's pages, Home, the Studio
 * editor) the children render in place.
 */
import {
  createContext,
  useContext,
  useState,
  type ReactNode,
} from 'react'
import { createPortal } from 'react-dom'

type PageTabsTrailingSlot = {
  /** The shell draws product tabs on this page. */
  available: boolean
  /** The node at the right of the tab row, once it is mounted. */
  target: HTMLElement | null
}

const PageTabsTrailingContext = createContext<PageTabsTrailingSlot>({
  available: false,
  target: null,
})

export const PageTabsTrailingProvider = PageTabsTrailingContext.Provider

/** Shell side: the slot's state. */
export function usePageTabsTrailingSlot(available: boolean) {
  const [target, setTarget] = useState<HTMLElement | null>(null)
  return { slot: { available, target }, setTarget }
}

export function PageTabsTrailing({ children }: { children: ReactNode }) {
  const { available, target } = useContext(PageTabsTrailingContext)
  if (!available) return <>{children}</>
  return target ? createPortal(children, target) : null
}
