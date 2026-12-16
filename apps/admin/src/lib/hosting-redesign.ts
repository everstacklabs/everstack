import { createContext, useContext } from 'react'

export const HostingRedesign = createContext(false)

export function useHostingRedesign() {
  return useContext(HostingRedesign)
}
