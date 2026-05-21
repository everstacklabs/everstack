import { useEffect, useState } from 'react'

// Diagnostic status panel for the Shell tab. Replaces the previous
// one-line "Connected / Reconnecting / Disconnected" status with
// enough surface to debug a misbehaving session without DevTools:
//
//   ● Connected · ws · 3m 24s
//     Session: a8f3c2…
//
//   ↻ Reconnecting · attempt 3 · next in 4s
//     Last close: 1006 abnormal closure
//
//   ● Disconnected · gave up
//     [Reconnect]
//
// Designed to render in the existing thin status strip across the top
// of the terminal — no expansion / overlay. Two text lines, the
// second smaller and dimmer for context.
//
// Why these specific fields:
//   - transport (ws/vsock): visible signal for the Phase 5b rollout
//   - uptime: helps users notice "this session has been alive for
//     hours, why is it suddenly dropping" patterns
//   - reconnect attempt + countdown: tells the user the client IS
//     trying, vs. "we gave up." The previous status only showed
//     "Reconnecting…" with no indication of progress.
//   - last close code: 1006 = abnormal (network); 1011 = server
//     killed it; 1000 = clean. Distinguishes "your network blipped"
//     from "the gateway/sandbox went away."
//   - session id (short): for support — operators can correlate
//     the UI's session with logs/metrics.

interface ShellStatusPanelProps {
    isConnected: boolean
    isReconnecting: boolean
    reattached: boolean
    transport: string
    reconnectAttempt: number
    nextRetryAtMs: number | null
    lastCloseCode: number | null
    lastCloseReason: string
    connectedAtMs: number | null
    shellSessionId: string
    onReconnect: () => void
}

export function ShellStatusPanel({
    isConnected,
    isReconnecting,
    reattached,
    transport,
    reconnectAttempt,
    nextRetryAtMs,
    lastCloseCode,
    lastCloseReason,
    connectedAtMs,
    shellSessionId,
    onReconnect,
}: ShellStatusPanelProps) {
    // Live ticker — drives the uptime and countdown displays without
    // requiring the parent to re-render on a schedule. 1s is fine for
    // both: uptime is shown to second precision, countdown is whole
    // seconds. setState in an effect-based interval, not on every
    // requestAnimationFrame — far less work for the React reconciler.
    const [now, setNow] = useState(() => Date.now())
    useEffect(() => {
        const id = setInterval(() => setNow(Date.now()), 1000)
        return () => clearInterval(id)
    }, [])

    // Compute display strings up front so the JSX is just composition.
    const stateColor = isConnected
        ? 'bg-green-500'
        : isReconnecting
          ? 'bg-yellow-500 animate-pulse'
          : 'bg-red-500'

    const stateLabel = isConnected
        ? reattached
            ? 'Reconnected'
            : 'Connected'
        : isReconnecting
          ? 'Reconnecting'
          : 'Disconnected'

    const uptimeLabel = connectedAtMs ? formatUptime(now - connectedAtMs) : ''
    const countdownLabel =
        isReconnecting && nextRetryAtMs ? formatCountdown(nextRetryAtMs - now) : ''

    const closeReasonLabel = formatCloseReason(lastCloseCode, lastCloseReason)
    const shortSessionId =
        shellSessionId.length > 12 ? shellSessionId.slice(0, 8) + '…' : shellSessionId

    return (
        <div className="flex items-center gap-2 px-4 py-1 bg-brand-main-900 border-b border-brand-main-700">
            {/* State dot */}
            <div className={`w-2 h-2 rounded-full ${stateColor}`} />

            {/* Primary line: state + key facts */}
            <span className="text-xs text-white/70 flex items-center gap-1.5">
                <span className="font-medium">{stateLabel}</span>

                {/* Uptime when connected */}
                {isConnected && uptimeLabel && (
                    <span className="text-white/40">·</span>
                )}
                {isConnected && uptimeLabel && (
                    <span className="text-white/50 tabular-nums">{uptimeLabel}</span>
                )}

                {/* Transport chip — ws / vsock visibility during rollout */}
                {transport && isConnected && (
                    <>
                        <span className="text-white/40">·</span>
                        <span
                            className="text-[10px] uppercase font-mono px-1.5 py-0.5 rounded border border-brand-main-700 text-white/50"
                            title={transportTooltip(transport)}
                        >
                            {transport}
                        </span>
                    </>
                )}

                {/* Reconnect countdown */}
                {isReconnecting && (
                    <>
                        <span className="text-white/40">·</span>
                        <span className="text-white/50">
                            attempt {reconnectAttempt}
                        </span>
                        {countdownLabel && (
                            <>
                                <span className="text-white/40">·</span>
                                <span className="text-white/50 tabular-nums">
                                    next in {countdownLabel}
                                </span>
                            </>
                        )}
                    </>
                )}
            </span>

            {/* Secondary line: context (close reason or session id) — hidden when
                there's nothing useful to show */}
            {!isConnected && closeReasonLabel && (
                <span className="text-[11px] text-white/40 ml-2 truncate" title={closeReasonLabel}>
                    {closeReasonLabel}
                </span>
            )}
            {isConnected && shortSessionId && (
                <span
                    className="text-[11px] text-white/40 ml-2 font-mono"
                    title={`Session: ${shellSessionId}`}
                >
                    {shortSessionId}
                </span>
            )}

            <div className="flex-1" />

            {/* Reconnect affordance only when fully stopped (not retrying) */}
            {!isConnected && !isReconnecting && (
                <button
                    onClick={onReconnect}
                    className="text-xs text-brand-secondary-400 hover:text-brand-secondary-300"
                >
                    Reconnect
                </button>
            )}
        </div>
    )
}

// formatUptime turns a millisecond duration into a compact human label.
// Under a minute: "Ns". Under an hour: "Mm Ss". Otherwise: "Hh Mm".
// Drops trailing zero parts so "3m 0s" renders as "3m".
function formatUptime(ms: number): string {
    if (ms < 0) return ''
    const totalSeconds = Math.floor(ms / 1000)
    if (totalSeconds < 60) return `${totalSeconds}s`
    const minutes = Math.floor(totalSeconds / 60)
    const seconds = totalSeconds % 60
    if (minutes < 60) {
        return seconds > 0 ? `${minutes}m ${seconds}s` : `${minutes}m`
    }
    const hours = Math.floor(minutes / 60)
    const remMin = minutes % 60
    return remMin > 0 ? `${hours}h ${remMin}m` : `${hours}h`
}

// formatCountdown renders "next in X" timing for the reconnect.
// Sub-second values show as "<1s" so the user sees movement rather
// than a static "0s" frame for hundreds of ms.
function formatCountdown(ms: number): string {
    if (ms <= 0) return 'now'
    if (ms < 1000) return '<1s'
    return `${Math.ceil(ms / 1000)}s`
}

// formatCloseReason maps WebSocket close codes to short, recognisable
// labels. RFC 6455 + commonly-observed-in-production codes only —
// fall back to the raw code for anything else.
function formatCloseReason(code: number | null, reason: string): string {
    if (code === null) return ''
    const explicit = reason.trim()
    if (explicit) {
        return `${code}: ${explicit}`
    }
    switch (code) {
        case 1000:
            return '1000 normal'
        case 1001:
            return '1001 going away (server shutdown or tab close)'
        case 1006:
            return '1006 abnormal closure (likely network drop)'
        case 1011:
            return '1011 server error (gateway killed connection)'
        case 1012:
            return '1012 service restart'
        case 1013:
            return '1013 try again later (server overload)'
        case 4000:
            return '4000 sandbox is gone — start a new shell'
        default:
            return `${code}`
    }
}

function transportTooltip(transport: string): string {
    switch (transport) {
        case 'ws':
            return 'Shell carried over HTTP/WebSocket (Phase 5b). Independent of vsock.'
        case 'vsock':
            return 'Shell carried over vsock (legacy). Phase 5b migrates this off vsock; set FCAGENT_SHELL_TRANSPORT=ws on the fcagent to flip.'
        default:
            return `Transport: ${transport}`
    }
}
