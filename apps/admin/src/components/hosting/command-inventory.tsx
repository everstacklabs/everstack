import type { ReactNode } from 'react'
import type { HostingInfo } from '@/components/layout/shell/hosting-scope'
import { hostingInfo } from './map-facts'
import { useHostingMap } from './use-hosting-map'

// Outside Hosting, load the same bounded picker inventory only while
// someone is actively looking for a resource in the command palette.
export default function CommandInventory({ children }: { children: (info: HostingInfo) => ReactNode }) {
  const data = useHostingMap(0, {})
  return children(hostingInfo(data))
}
