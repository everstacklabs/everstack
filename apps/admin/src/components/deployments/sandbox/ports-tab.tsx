import { ListEmpty } from '@/components/layout/shell/list-empty'
import { Waypoints } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { Link } from '@tanstack/react-router'
import { replayBlock } from '@/lib/replay-privacy'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { useActiveInstance, useSandboxContext } from './sandbox-context'
import { isSandboxRunning } from './lifecycle'
import { ConsoleConfirm } from './console-panel'
import { usePermissions } from '@/hooks/auth/use-permissions'
import { toast } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { ui } from '@everstack/ui'
import { activeOrgHeaders, getActiveOrgId } from '@/lib/active-org'
import { getApiBaseUrl } from '@/lib/api-url'
import { getSandboxPreviewUrl } from '@/server/sandbox'

const { Button, Input, Label, Dialog, DialogContent, DialogHeader, DialogTitle, DialogFooter } = ui

// ─── Types ──────────────────────────────────────────────────────────

interface SandboxPort {
    port: number
    protocol: string
    url: string
    subdomain: string
    status: string
    createdAt: string
}

interface DetectedPort {
    port: number
    protocol: string
    address: string
    pid: number
    process: string
    isExposed: boolean
}

// ─── API Functions ──────────────────────────────────────────────────

const baseUrl = getApiBaseUrl()

async function fetchPorts(sessionId: string): Promise<SandboxPort[]> {
    const res = await fetch(`${baseUrl}/v1/sandbox/${sessionId}/ports`, { credentials: 'include' })
    if (!res.ok) throw new Error("Couldn't load this sandbox's ports. Try again in a moment.")
    const data = await res.json()
    return data.ports ?? []
}

async function fetchDetectedPorts(sessionId: string): Promise<DetectedPort[]> {
    const res = await fetch(`${getApiBaseUrl()}/v1/sandbox/${encodeURIComponent(sessionId)}/ports/detect`, { credentials: 'include', headers: activeOrgHeaders() })
    if (!res.ok) return [] // non-fatal — detection may not be supported
    const data = await res.json()
    return data.ports ?? []
}

async function exposePort(sessionId: string, port: number, protocol: string): Promise<SandboxPort> {
    const res = await fetch(`${baseUrl}/v1/sandbox/${sessionId}/ports`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        credentials: 'include',
        body: JSON.stringify({ port, protocol }),
    })
    if (!res.ok) throw new Error(`Couldn't expose port ${port}. Try again, and contact support if it keeps failing.`)
    return res.json()
}

// generateSignedPreviewURL uses the ConnectRPC client (same pattern as stopSandbox, reviveSandbox, etc.)
// so it goes through the correct /everstack.agents.v1.AgentsService/GetSandboxPreviewUrl path.
async function generateSignedPreviewURL(
    tenantId: string,
    sandboxId: string,
    port: number,
    expiresInSeconds = 3600,
): Promise<string> {
    const result = await getSandboxPreviewUrl(tenantId, sandboxId, port, expiresInSeconds)
    return result.url
}

async function unexposePort(sessionId: string, port: number, protocol: string): Promise<void> {
    const res = await fetch(`${baseUrl}/v1/sandbox/${sessionId}/ports/${port}?protocol=${protocol}`, {
        method: 'DELETE',
        credentials: 'include',
    })
    if (!res.ok) throw new Error(`Couldn't close port ${port}. Try again in a moment.`)
}

// ─── Hooks ──────────────────────────────────────────────────────────

const PORTS_KEY = ['sandbox-ports']
const DETECTED_PORTS_KEY = ['sandbox-detected-ports']

export function useSandboxPorts(sessionId: string | undefined) {
    return useQuery({
        queryKey: [...PORTS_KEY, sessionId],
        queryFn: () => fetchPorts(sessionId!),
        enabled: !!sessionId,
        refetchInterval: 5000,
    })
}

export const LOCALHOST_PREVIEW_HINT = "If the preview can't reach it, recreate the sandbox or start it with --host 0.0.0.0"

export const isLocalOnly = (address?: string) => {
    const host = (address ?? '').split('%')[0].replace(/^\[|\]$/g, '').toLowerCase()
    return host.startsWith('127.') || host.startsWith('::ffff:127.') || host === '::1' || host === 'localhost'
}

export function isLocalPreviewPort(listeners: DetectedPort[], port: number) {
    const matches = listeners.filter((listener) => listener.port === port && listener.protocol?.toLowerCase() !== 'udp')
    return matches.length > 0 && matches.every((listener) => isLocalOnly(listener.address))
}

const isLikelyAppPort = (port: number) =>
    (port >= 3000 && port <= 3999) ||
    port === 4173 ||
    (port >= 5000 && port <= 5999) ||
    (port >= 8000 && port <= 8999)

export const comparePreviewPorts = (a: number, b: number) =>
    Number(isLikelyAppPort(b)) - Number(isLikelyAppPort(a)) || a - b

export const canSuggestPreviewPort = (port: number) => port > 0 && port < 32768

export function useDetectedPorts(sessionId: string | undefined) {
    return useQuery({
        queryKey: [...DETECTED_PORTS_KEY, sessionId, getApiBaseUrl(), getActiveOrgId()],
        queryFn: () => fetchDetectedPorts(sessionId!),
        enabled: !!sessionId,
        refetchInterval: 5000,
    })
}

export function useExposePort(sessionId: string | undefined) {
    const queryClient = useQueryClient()
    return useMutation({
        mutationFn: ({ port, protocol }: { port: number; protocol: string }) =>
            exposePort(sessionId!, port, protocol),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: [...PORTS_KEY, sessionId] })
            queryClient.invalidateQueries({ queryKey: [...DETECTED_PORTS_KEY, sessionId] })
        },
    })
}

function useUnexposePort(sessionId: string | undefined) {
    const queryClient = useQueryClient()
    return useMutation({
        mutationFn: ({ port, protocol }: { port: number; protocol: string }) =>
            unexposePort(sessionId!, port, protocol),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: [...PORTS_KEY, sessionId] })
            queryClient.invalidateQueries({ queryKey: [...DETECTED_PORTS_KEY, sessionId] })
        },
    })
}

// ─── Status Helpers ─────────────────────────────────────────────────

const STATUS_DOT_COLORS: Record<string, string> = {
    active: 'bg-success-solid',
    listening: 'bg-success-solid',
    pending: 'bg-warning-solid',
    closed: 'bg-brand-main-450',
    error: 'bg-danger-solid',
}

const STATUS_LABELS: Record<string, string> = {
    active: 'Open',
    listening: 'Open',
    pending: 'Opening',
    closed: 'Closed',
    error: 'Not reachable',
}

/** The word a port's status badge shows; raw values never reach the page. */
export function portStatusLabel(status: string): string {
    return STATUS_LABELS[status] ?? 'Unknown'
}

function copyToClipboard(text: string) {
    navigator.clipboard.writeText(text).then(
        () => toast.success('URL copied'),
        () => toast.error("Couldn't copy the URL"),
    )
}

// ─── Ports section (Network tab) ────────────────────────────────────

const PORT_ROW = 'grid items-center gap-x-4 px-4 grid-cols-[minmax(0,1fr)_auto] md:grid-cols-[150px_120px_minmax(0,1fr)_auto]'
const ICON_BUTTON = 'grid size-7 shrink-0 place-items-center rounded-md text-brand-main-400 hover:bg-[var(--es-hover)] hover:text-brand-main-100 disabled:opacity-50'

/**
 * The ports a sandbox serves: the ones exposed with a public URL, then the
 * ones something is listening on that nobody exposed yet. Lives on Network,
 * next to the traffic those ports receive.
 */
export function PortsSection() {
    const [dialogOpen, setDialogOpen] = useState(false)
    const [newPort, setNewPort] = useState('')
    const { activeSessionId, activeSandboxId: sandboxId } = useSandboxContext()
    const { instance, loading } = useActiveInstance()
    // A stopped sandbox keeps its session id; only talk to it while it runs.
    const running = !!instance && isSandboxRunning(instance)
    const sessionId = running ? activeSessionId : undefined
    const canEdit = usePermissions().can('resource:edit')
    const [closing, setClosing] = useState<{ port: number; protocol: string }>()
    const [sharingPort, setSharingPort] = useState<number | null>(null)

    const { data: ports, isLoading, error } = useSandboxPorts(sessionId)
    const { data: detectedPorts, isLoading: detectedLoading } = useDetectedPorts(sessionId)
    const exposeMutation = useExposePort(sessionId)
    const unexposeMutation = useUnexposePort(sessionId)

    const unexposed = (detectedPorts ?? [])
        .filter((dp) => !dp.isExposed)
        .sort((a, b) => comparePreviewPorts(a.port, b.port))

    // The backend forwards TCP only, so there is no protocol choice.
    const expose = (port: number, after?: () => void) => {
        if (!sessionId) return
        exposeMutation.mutate(
            { port, protocol: 'tcp' },
            {
                onSuccess: () => {
                    toast.success(`Port ${port} exposed`)
                    after?.()
                },
                onError: (err) => toast.error(err.message),
            },
        )
    }

    const submitDialog = () => {
        const port = parseInt(newPort, 10)
        if (isNaN(port) || port < 1 || port > 65535) {
            toast.error('Port must be between 1 and 65535')
            return
        }
        expose(port, () => {
            setDialogOpen(false)
            setNewPort('')
        })
    }

    const close = (port: number, protocol: string) => {
        if (!sessionId) {
            setClosing(undefined)
            return
        }
        unexposeMutation.mutate(
            { port, protocol },
            {
                onSuccess: () => {
                    setClosing(undefined)
                    toast.success(`Port ${port} closed`)
                },
                onError: (err) => {
                    setClosing(undefined)
                    toast.error(err.message)
                },
            },
        )
    }

    const share = async (port: number) => {
        if (!sandboxId) return
        setSharingPort(port)
        try {
            const url = await generateSignedPreviewURL(instance?.tenantId ?? '', sandboxId, port)
            await navigator.clipboard.writeText(url)
            toast.success('Signed preview link copied. It works for one hour.')
        } catch {
            toast.error("Couldn't make a signed link. Try again in a moment.")
        } finally {
            setSharingPort(null)
        }
    }

    let body: ReactNode
    if (!sessionId) {
        body = loading ? null : <PortNote>{instance ? 'Start the sandbox to see and expose its ports.' : 'Sandbox not found.'}</PortNote>
    } else if (isLoading) {
        body = <PortNote>Loading ports…</PortNote>
    } else if (error) {
        body = <PortNote tone="bad">{error.message}</PortNote>
    } else if ((ports ?? []).length === 0 && unexposed.length === 0) {
        body = detectedLoading ? (
            <PortNote>Looking for servers listening inside the sandbox…</PortNote>
        ) : (
            <ListEmpty compact icon={Waypoints} title="No servers listening">
                Start a server in the sandbox to expose a port here.
            </ListEmpty>
        )
    } else {
        body = (
            <ul className="border-t border-[var(--es-edge)]">
                {(ports ?? []).map((p) => (
                    <li key={`${p.port}-${p.protocol}`} aria-label={`Port ${p.port}`} className={`${PORT_ROW} min-h-10 border-b border-[var(--es-edge)] py-2`}>
                        <span className="truncate font-mono text-[13px] font-semibold text-brand-main-50">:{p.port}</span>
                        <span className="hidden items-center gap-1.5 text-[13px] text-brand-main-100 md:inline-flex">
                            <span className={`size-1.5 rounded-full ${STATUS_DOT_COLORS[p.status] ?? STATUS_DOT_COLORS.closed}`} aria-hidden="true" />
                            {portStatusLabel(p.status)}
                        </span>
                        <span className="hidden min-w-0 font-mono text-xs text-brand-main-300 wrap-anywhere md:block">
                            {p.url || 'No public URL'}
                        </span>
                        <span className="flex items-center justify-end gap-0.5">
                            {p.url && (
                                <button type="button" className={ICON_BUTTON} aria-label={`Copy URL for port ${p.port}`} title="Copy URL" onClick={() => copyToClipboard(p.url)}>
                                    <Iconify.Icon icon="lucide:copy" className="size-3.5" />
                                </button>
                            )}
                            {p.url && sandboxId && (isLocalPreviewPort(detectedPorts ?? [], p.port) ? (
                                <Link
                                    to="/deployments/sandboxes/$sandboxId"
                                    params={{ sandboxId }}
                                    search={{ panel: 'preview', port: p.port }}
                                    aria-label={`Open preview for port ${p.port}`}
                                    title={LOCALHOST_PREVIEW_HINT}
                                    className={ICON_BUTTON}
                                >
                                    <Iconify.Icon icon="lucide:arrow-up-right" className="size-3.5" />
                                </Link>
                            ) : (
                                <a {...replayBlock} href={p.url} target="_blank" rel="noopener noreferrer" className={ICON_BUTTON} aria-label={`Open port ${p.port} in a new tab`} title="Open in a new tab">
                                    <Iconify.Icon icon="lucide:arrow-up-right" className="size-3.5" />
                                </a>
                            ))}
                            {p.url && sandboxId && (
                                <button
                                    type="button"
                                    className={ICON_BUTTON}
                                    disabled={sharingPort === p.port}
                                    aria-label={`Copy a signed link for port ${p.port}`}
                                    title="Copy a signed link (works for one hour)"
                                    onClick={() => void share(p.port)}
                                >
                                    <Iconify.Icon icon={sharingPort === p.port ? 'lucide:loader' : 'lucide:share'} className="size-3.5" />
                                </button>
                            )}
                            {canEdit && (
                                <button
                                    type="button"
                                    className={ICON_BUTTON}
                                    disabled={unexposeMutation.isPending}
                                    aria-label={`Close port ${p.port}`}
                                    title="Close port"
                                    onClick={() => setClosing({ port: p.port, protocol: p.protocol })}
                                >
                                    <Iconify.Icon icon="lucide:x" className="size-3.5" />
                                </button>
                            )}
                        </span>
                    </li>
                ))}
                {unexposed.map((dp) => (
                    <li key={`${dp.address}-${dp.port}-${dp.protocol}`} aria-label={`Port ${dp.port}, not exposed`} className={`${PORT_ROW} min-h-10 border-b border-[var(--es-edge)] py-2`}>
                        <span className="truncate font-mono text-[13px] font-semibold text-brand-main-200">:{dp.port}</span>
                        <span className="hidden text-[13px] text-brand-main-400 md:block">Not exposed</span>
                        <span className="hidden min-w-0 truncate text-xs text-brand-main-400 md:block" title={isLocalOnly(dp.address) ? LOCALHOST_PREVIEW_HINT : undefined}>
                            {[dp.process, isLocalOnly(dp.address) && 'localhost only'].filter(Boolean).join(' · ') || 'Listening'}
                        </span>
                        <span className="flex items-center justify-end gap-0.5">
                            {sandboxId && isLocalOnly(dp.address) && dp.protocol?.toLowerCase() !== 'udp' && (
                                <Link
                                    to="/deployments/sandboxes/$sandboxId"
                                    params={{ sandboxId }}
                                    search={{ panel: 'preview', port: dp.port }}
                                    aria-label={`Open preview for port ${dp.port}`}
                                    title={LOCALHOST_PREVIEW_HINT}
                                    className={ICON_BUTTON}
                                >
                                    <Iconify.Icon icon="lucide:arrow-up-right" className="size-3.5" />
                                </Link>
                            )}
                            {canEdit && (
                                <Button size="xs" variant="outline" disabled={exposeMutation.isPending} onClick={() => expose(dp.port)}>
                                    Expose
                                </Button>
                            )}
                        </span>
                    </li>
                ))}
            </ul>
        )
    }

    return (
        <section aria-label="Ports" className="pt-3">
            <div className={`${PORT_ROW} h-8 text-xs text-brand-main-400`}>
                <h2 className="font-medium text-brand-main-200">Ports</h2>
                <span className="hidden md:block">Status</span>
                <span className="hidden md:block">Public URL</span>
                <span className="flex justify-end">
                    {canEdit && sessionId && (
                        <button type="button" onClick={() => setDialogOpen(true)} className="text-brand-main-100 underline decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-50">
                            Expose a port
                        </button>
                    )}
                </span>
            </div>
            {body}

            <ConsoleConfirm
                open={!!closing}
                title={`Close port ${closing?.port ?? ''}?`}
                description="Its public URL and any shared links stop working. You can expose the port again later."
                confirmLabel="Close port"
                pending={unexposeMutation.isPending}
                onCancel={() => setClosing(undefined)}
                onConfirm={() => closing && close(closing.port, closing.protocol)}
            />

            <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Expose a port</DialogTitle>
                    </DialogHeader>
                    <div className="space-y-1.5 py-2">
                        <Label htmlFor="portNumber">Port</Label>
                        <Input
                            id="portNumber"
                            type="number"
                            value={newPort}
                            onChange={(e) => setNewPort(e.target.value)}
                            placeholder="3000"
                            min={1}
                            max={65535}
                            className="w-full"
                            onKeyDown={(e) => {
                                if (e.key === 'Enter') submitDialog()
                            }}
                        />
                        <p className="text-xs leading-relaxed text-brand-main-400">
                            TCP only. It gets a public URL, and a signed link gives its holder access until the link expires, including to services bound to localhost.
                        </p>
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setDialogOpen(false)}>Cancel</Button>
                        <Button onClick={submitDialog} disabled={exposeMutation.isPending || !newPort}>
                            {exposeMutation.isPending ? 'Exposing…' : 'Expose'}
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </section>
    )
}

function PortNote({ children, tone }: { children: ReactNode; tone?: 'bad' }) {
    return (
        <p className={`border-t border-[var(--es-edge)] px-4 py-4 text-[13px] ${tone === 'bad' ? 'text-danger' : 'text-brand-main-400'}`}>
            {children}
        </p>
    )
}
