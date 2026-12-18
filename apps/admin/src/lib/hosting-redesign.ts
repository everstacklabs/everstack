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
