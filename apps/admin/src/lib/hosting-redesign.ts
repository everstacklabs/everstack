import { createContext, useContext } from 'react'

export const HostingRedesign = createContext(false)

export function useHostingRedesign() {
  return useContext(HostingRedesign)
}

// The Deployments nav and entry page. Only a confirmed capability turns it
// on; every other instance keeps the original console.
export const DeploymentsNav = createContext(false)

export function useDeploymentsNav() {
  return useContext(DeploymentsNav)
}

// Whether the gateway has answered the capability read since mount. A failed
// read is no answer: nothing may treat it as off.
export const DeploymentsSettled = createContext(true)

export function useDeploymentsSettled() {
  return useContext(DeploymentsSettled)
}

// The Deployments project and thing pages. Only a confirmed capability, on
// top of the nav, turns them on; everywhere else master's pages stay.
export const DeploymentsPages = createContext(false)

export function useDeploymentsPages() {
  return useContext(DeploymentsPages)
}
