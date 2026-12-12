// Connecting a GitHub account: start the App install, and link the
// installation when GitHub sends the user back to this page with
// ?installation_id=...&setup_action=install. The link runs on the route,
// whatever else is open, so the return never dead-ends.
import { useCallback, useEffect, useRef, useState } from 'react'
import { toast } from '@everstack/ui/components'
import { getApiBaseUrl } from '@/lib/api-url'
import { useSession } from '@/hooks/auth'
import { useGitHubInstallations, useLinkGitHubInstallation } from '@/hooks/integrations/use-github'
import { cleanErrorMessage } from '@/lib/feature-gate-error'
import { redactUrls } from './destination-test'
import type { GitHubInstallation } from '@/server/github'

export const RETURN_PATH = '/settings/integrations'

/** Opens the GitHub App install, or the manifest flow that creates the App. */
export function startGitHubInstall(organizationId: string | undefined) {
  if (!organizationId) {
    toast.error('Organization context is unavailable. Refresh and try again.')
    return
  }
  const explicit = import.meta.env.VITE_GITHUB_APP_INSTALL_URL?.trim()
  const slug = import.meta.env.VITE_GITHUB_APP_SLUG?.trim()
  const installUrl = explicit || (slug ? `https://github.com/apps/${slug}/installations/new` : null)
  if (installUrl) {
    if (!window.open(installUrl, '_blank', 'noopener,noreferrer')) {
      toast.error('Unable to open the GitHub install page. Allow pop-ups and try again.')
    }
    return
  }
  const start = new URL('/integrations/github/manifest/start', getApiBaseUrl())
  start.searchParams.set('tenant_id', organizationId)
  start.searchParams.set('return_to', RETURN_PATH)
  window.location.assign(start.toString())
}

/** The installation's page on GitHub, where its repositories are chosen. */
export function installationSettingsUrl(account: Pick<GitHubInstallation, 'accountLogin' | 'accountType' | 'installationId'>) {
  const id = encodeURIComponent(String(account.installationId))
  return account.accountType === 'Organization'
    ? `https://github.com/organizations/${encodeURIComponent(account.accountLogin)}/settings/installations/${id}`
    : `https://github.com/settings/installations/${id}`
}

/** A positive whole installation id from the query string, or undefined. */
export function parseInstallationId(raw: unknown): number | undefined {
  const n = typeof raw === 'number' ? raw : typeof raw === 'string' ? Number(raw) : NaN
  return Number.isFinite(n) && n > 0 ? Math.trunc(n) : undefined
}

export type GitHubReturn =
  | { kind: 'linking' }
  | { kind: 'linked'; installationId: number; installation?: GitHubInstallation }
  | { kind: 'requested' }
  | { kind: 'failed'; installationId: number; message: string }

/**
 * Links the installation GitHub returned with, once per id, then clears the
 * return parameters from the URL. The result stays on the page until the
 * user leaves it.
 */
export function useGitHubReturn(installationId: number | undefined, setupAction: string | undefined, clearParams: () => void) {
  const { data: session } = useSession()
  const orgId = session?.user?.organizations?.[0]?.id
  const installs = useGitHubInstallations()
  const link = useLinkGitHubInstallation()
  const [state, setState] = useState<GitHubReturn>()
  const attempted = useRef(new Set<number>())

  const run = useCallback(
    async (id: number) => {
      setState({ kind: 'linking' })
      try {
        const installation = await link.mutateAsync({ installationId: id })
        setState({ kind: 'linked', installationId: id, installation })
      } catch (error) {
        setState({ kind: 'failed', installationId: id, message: redactUrls(cleanErrorMessage(error)).replace(/^linkGitHubInstallation:\s*/, '') })
      }
    },
    [link],
  )

  useEffect(() => {
    if (setupAction === 'request' && installationId === undefined) {
      setState({ kind: 'requested' })
      clearParams()
      return
    }
    if (installationId === undefined || !orgId || installs.isLoading) return
    if (attempted.current.has(installationId)) return
    attempted.current.add(installationId)
    clearParams()
    if (installs.data?.some((i) => i.installationId === installationId)) {
      setState({ kind: 'linked', installationId })
      return
    }
    void run(installationId)
  }, [installationId, setupAction, orgId, installs.isLoading, installs.data, clearParams, run])

  const retry = useCallback(() => {
    if (state?.kind === 'failed') void run(state.installationId)
  }, [state, run])

  return { state, retry }
}
