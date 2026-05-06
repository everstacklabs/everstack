import posthog from 'posthog-js'
import { env } from '@/env'

let initialized = false

export function initPostHog(): void {
  if (initialized) return
  if (typeof window === 'undefined') return




  posthog.register({ surface: 'admin', app_env: detectAppEnv() })

  initialized = true
}

function detectAppEnv(): 'production' | 'development' | 'preview' {
  if (import.meta.env.DEV) return 'development'
  const host = window.location.hostname
  if (host.endsWith('.everstack.ai')) return 'production'
  return 'preview'
}

export function identifyUser(args: {
  userId: string
  email?: string
  name?: string
  organizationId?: string
  organizationSlug?: string
  organizationName?: string
}): void {
  if (!initialized) return
  posthog.identify(args.userId, {
    email: args.email,
    name: args.name,
  })
}

export function resetPostHog(): void {
  if (!initialized) return
  posthog.reset()
}

export function capturePageview(path: string): void {
  if (!initialized) return
  posthog.capture('$pageview', { $current_url: window.location.origin + path })
}

export function captureEvent(event: string, props?: Record<string, unknown>): void {
  if (!initialized) return
  posthog.capture(event, props)
}

export { posthog }
