import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import {
    useGitHubInstallations,
    useLinkGitHubInstallation,
    useRemoveGitHubInstallation,
} from '@/hooks/integrations/use-github'
import { getApiBaseUrl } from '@/lib/api-url'
import { useSession } from '@/hooks/auth'
import { useEffect, useMemo, useRef, useState } from 'react'
import type { IntegrationStatus } from './integration-card'

const {
    Button,
    Badge,
    Card,
    CardContent,
    Switch,
    Select,
    SelectTrigger,
    SelectValue,
    SelectContent,
    SelectItem,
} = ui

function parseRedirectInstallationId(): number | null {
    if (typeof window === 'undefined') return null
    const params = new URLSearchParams(window.location.search)
    const raw = params.get('installation_id')
    if (!raw) return null
    const parsed = Number(raw)
    if (!Number.isFinite(parsed) || parsed <= 0) return null
    return Math.trunc(parsed)
}

type GitHubIntegrationProps = {
    name?: string
    icon?: string
    category?: string
    status?: IntegrationStatus
    description?: string
    capabilities?: string[]
}

const STATUS_LABELS: Record<IntegrationStatus, string> = {
    live: 'Enabled',
    beta: 'Beta',
    coming_soon: 'Planned',
}

const STATUS_TONE: Record<IntegrationStatus, string> = {
    live: 'border-brand-secondary-500/60 bg-brand-secondary-600/15 text-brand-secondary-200',
    beta: 'border-brand-main-500 bg-brand-main-800/45 text-brand-main-100',
    coming_soon: 'border-brand-main-600 bg-brand-main-900/40 text-zinc-300',
}

function formatDate(value?: string): string {
    if (!value) return 'Not connected'
    const parsed = new Date(value)
    if (Number.isNaN(parsed.getTime())) return 'Not connected'
    return parsed.toLocaleDateString()
}

export function GitHubIntegration({
    name = 'GitHub',
    icon = 'mdi:github',
    category = 'Source Control',
    status = 'beta',
    description = 'Automate pull request and commit workflows and keep issues synced both ways.',
    capabilities = [
        'Org-level app installation',
        'Repository listing',
        'Branch discovery',
        'Sandbox source import',
    ],
}: GitHubIntegrationProps) {
    const { data: installations, isLoading } = useGitHubInstallations()
    const { data: session } = useSession()
    const { mutateAsync: linkInstallationAsync, isPending: isLinkingInstallation } = useLinkGitHubInstallation()
    const removeInstallation = useRemoveGitHubInstallation()
    const [confirmRemoveId, setConfirmRemoveId] = useState<number | null>(null)
    const [redirectInstallationId, setRedirectInstallationId] = useState<number | null>(() =>
        parseRedirectInstallationId()
    )
    const [branchFormat, setBranchFormat] = useState('feature/identifier-title')
    const [openPrsWith, setOpenPrsWith] = useState('github')
    const [privateReposEnabled, setPrivateReposEnabled] = useState(true)
    const [publicReposEnabled, setPublicReposEnabled] = useState(false)
    const [includeDescriptions, setIncludeDescriptions] = useState(true)
    const autoLinkAttemptedRef = useRef<Set<number>>(new Set())

    const organizationId = session?.user?.organizations?.[0]?.id
    const enabledBy = session?.user?.user?.name || session?.user?.user?.email || 'Workspace admin'
    const connectedDate = formatDate(installations?.[0]?.createdAt)
    const effectiveStatus: IntegrationStatus = installations?.length ? 'live' : status

    const appInstallUrl = useMemo(() => {
        const explicitUrl = import.meta.env.VITE_GITHUB_APP_INSTALL_URL?.trim()
        if (explicitUrl) return explicitUrl

        const appSlug = import.meta.env.VITE_GITHUB_APP_SLUG?.trim()
        if (appSlug) {
            return `https://github.com/apps/${appSlug}/installations/new`
        }

        return null
    }, [])

    const handleConnect = () => {
        if (!organizationId) {
            toast.error('Organization context is unavailable. Refresh and try again.')
            return
        }

        if (appInstallUrl) {
            const popup = window.open(appInstallUrl, '_blank', 'noopener,noreferrer')
            if (!popup) {
                toast.error('Unable to open GitHub install page. Check popup blocker settings and try again.')
            }
            return
        }

        const startURL = new URL('/integrations/github/manifest/start', getApiBaseUrl())
        startURL.searchParams.set('tenant_id', organizationId)
        startURL.searchParams.set('return_to', '/settings/integrations')
        window.location.assign(startURL.toString())
    }

    const handleRemove = (installationId: number) => {
        removeInstallation.mutate({ installationId }, { onSuccess: () => setConfirmRemoveId(null) })
    }

    useEffect(() => {
        if (!redirectInstallationId || !organizationId) return
        if (autoLinkAttemptedRef.current.has(redirectInstallationId)) return

        let cancelled = false
        autoLinkAttemptedRef.current.add(redirectInstallationId)

        const cleanupSearchParams = () => {
            if (typeof window === 'undefined') return
            const url = new URL(window.location.href)
            url.searchParams.delete('installation_id')
            url.searchParams.delete('setup_action')
            window.history.replaceState({}, '', `${url.pathname}${url.search}${url.hash}`)
        }

        const linkFromRedirect = async () => {
            if (installations?.some((inst) => inst.installationId === redirectInstallationId)) {
                cleanupSearchParams()
                setRedirectInstallationId(null)
                return
            }

            try {
                await linkInstallationAsync({ installationId: redirectInstallationId })
                if (!cancelled) {
                    toast.success('GitHub installation connected successfully.')
                }
            } catch (error) {
                if (!cancelled) {
                    const message = error instanceof Error ? error.message : 'Unknown error'
                    toast.error(`Failed to connect GitHub installation: ${message}`)
                }
            } finally {
                cleanupSearchParams()
                if (!cancelled) {
                    setRedirectInstallationId(null)
                }
            }
        }

        linkFromRedirect()

        return () => {
            cancelled = true
        }
    }, [installations, linkInstallationAsync, organizationId, redirectInstallationId])

}
