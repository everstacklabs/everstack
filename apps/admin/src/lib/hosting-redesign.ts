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

// Pinned and Recent on the server for this person. Off, they stay in this
// browser's storage, as before.
export const DeploymentsPersonal = createContext(false)

export function useDeploymentsPersonal() {
  return useContext(DeploymentsPersonal)
}

// Whether the first capability read after mount has finished.
export const DeploymentsSettled = createContext(true)

export function useDeploymentsSettled() {
  return useContext(DeploymentsSettled)
}

// Whether that read got an answer. A failed one settles the page too, but
// must not overwrite what this browser remembers.
export const DeploymentsAnswered = createContext(true)

export function useDeploymentsAnswered() {
  return useContext(DeploymentsAnswered)
}

// The Deployments project and thing pages. Only a confirmed capability, on
// top of the nav, turns them on; everywhere else master's pages stay.
export const DeploymentsPages = createContext(false)

export function useDeploymentsPages() {
  return useContext(DeploymentsPages)
}
