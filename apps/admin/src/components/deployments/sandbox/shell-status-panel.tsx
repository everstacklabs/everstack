// Minimal connection status strip for the Shell tab.
//
// Shows the user only what they need to act on: am I connected,
// am I reconnecting, am I disconnected. Anything operationally
// internal — uptime, transport (vsock/ws), session id, WS close
// code, reconnect attempt counter — is hidden. Those signals
// live in dev tools and metrics for operators; they have no
// place in a user-facing surface.

interface ShellStatusPanelProps {
    isConnected: boolean
    isReconnecting: boolean
    onReconnect: () => void
}

export function ShellStatusPanel({
    isConnected,
    isReconnecting,
    onReconnect,
}: ShellStatusPanelProps) {
    const stateColor = isConnected
        ? 'bg-green-500'
        : isReconnecting
          ? 'bg-yellow-500 animate-pulse'
          : 'bg-red-500'

    const stateLabel = isConnected
        ? 'Connected'
        : isReconnecting
          ? 'Reconnecting…'
          : 'Disconnected'

    return (
        <div className="flex items-center gap-2 px-4 py-1 bg-brand-main-900 border-b border-brand-main-700">
            <div className={`w-2 h-2 rounded-full ${stateColor}`} />
            <span className="text-xs text-white/70 font-medium">{stateLabel}</span>

            <div className="flex-1" />

            {/* Reconnect affordance only when fully stopped (not retrying). */}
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
