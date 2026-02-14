import { useEffect, useRef, useCallback } from 'react'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import { WebLinksAddon } from '@xterm/addon-web-links'
import { useSandboxShell } from '@/hooks/deployments/use-sandbox'
import '@xterm/xterm/css/xterm.css'

interface ShellTerminalProps {
    image: string
    sessionId: string
}

export function ShellTerminal({ image, sessionId }: ShellTerminalProps) {
    const termRef = useRef<HTMLDivElement>(null)
    const terminalRef = useRef<Terminal | null>(null)
    const fitAddonRef = useRef<FitAddon | null>(null)
    const { connect, send, resize, disconnect, isConnected } = useSandboxShell(sessionId)

    const handleReconnect = useCallback(() => {
        disconnect()
        if (terminalRef.current) {
            terminalRef.current.clear()
            terminalRef.current.write('\r\nReconnecting...\r\n')
        }
        setTimeout(() => {
            connect(
                (data) => terminalRef.current?.write(data),
                () => terminalRef.current?.write('\r\n\x1b[31m[Connection closed]\x1b[0m\r\n')
            )
            terminalRef.current?.focus()
        }, 500)
    }, [connect, disconnect])

    useEffect(() => {
        if (!termRef.current) return

        const terminal = new Terminal({
            cursorBlink: true,
            fontSize: 13,
            fontFamily: 'Menlo, Monaco, "Courier New", monospace',
            theme: {
                background: '#0d1117',
                foreground: '#c9d1d9',
                cursor: '#c9d1d9',
            },
            scrollback: 5000,
        })

        const fitAddon = new FitAddon()
        const webLinksAddon = new WebLinksAddon()
        terminal.loadAddon(fitAddon)
        terminal.loadAddon(webLinksAddon)

        terminal.open(termRef.current)

        terminalRef.current = terminal
        fitAddonRef.current = fitAddon

        // Startup banner — matches the go-figure "standard" figlet font used
        // by the server CLI in cmd/serve/config.go (showConfigSummary).
        const banner = [
            '  ____   ___  ____ _____  _    _     ___ ____  ',
            ' |  _ \\ / _ \\|  _ \\_   _|/ \\  | |   |_ _/ ___| ',
            ' | |_) | | | | |_) || | / _ \\ | |    | |\\___ \\ ',
            ' |  __/| |_| |  _ < | |/ ___ \\| |___ | | ___) |',
            ' |_|    \\___/|_| \\_\\|_/_/   \\_\\_____|___|____/ ',
        ]
        terminal.write('\x1b[38;5;141m' + banner.join('\r\n') + '\x1b[0m\r\n')
        terminal.write('\r\n')
        terminal.write(' \x1b[38;5;245mSandbox Shell \x1b[38;5;141m' + image + '\x1b[38;5;240m ·\x1b[38;5;245m Session \x1b[38;5;141m' + sessionId + '\x1b[0m\r\n')
        terminal.write(' \x1b[38;5;240m═════════════════════════════════════════════════════════════════════════════════\x1b[0m\r\n')
        terminal.write('\r\n')

        // Delay the initial fit until after the browser has computed layout.
        // Use double-rAF: the first frame may still have pending flex/grid
        // layout calculations; the second frame ensures the container has its
        // final dimensions so fit() computes correct rows/cols and the hidden
        // textarea is properly sized for keyboard focus.
        requestAnimationFrame(() => {
            requestAnimationFrame(() => {
                try {
                    fitAddon.fit()
                } catch {
                    // container may still have 0 dimensions; ResizeObserver will retry
                }
                terminal.focus()
            })
        })

        // Forward terminal input to WebSocket
        terminal.onData((data) => send(data))
        terminal.onResize(({ rows, cols }) => resize(rows, cols))

        // Connect WebSocket — on first data received, send the current terminal
        // dimensions so the Docker exec shell knows the correct window size.
        let sentInitialResize = false
        connect(
            (data) => {
                terminal.write(data)
                if (!sentInitialResize && terminal.rows > 0 && terminal.cols > 0) {
                    sentInitialResize = true
                    resize(terminal.rows, terminal.cols)
                }
            },
            () => terminal.write('\r\n\x1b[41m[Connection closed]\x1b[0m\r\n')
        )

        // Handle container resize
        const observer = new ResizeObserver(() => {
            try {
                fitAddon.fit()
            } catch {
                // ignore fit errors during unmount
            }
        })
        observer.observe(termRef.current)

        return () => {
            observer.disconnect()
            terminal.dispose()
            disconnect()
            terminalRef.current = null
            fitAddonRef.current = null
        }
    }, [sessionId]) // eslint-disable-line react-hooks/exhaustive-deps

    return (
        <div className="flex flex-col h-full">
            {/* Connection status bar */}
            <div className="flex items-center gap-2 px-4 py-1 bg-brand-main-900 border-b border-brand-main-700">
                <div className={`w-2 h-2 rounded-full ${isConnected ? 'bg-green-500' : 'bg-red-500'}`} />
                <span className="text-xs text-white/60">
                    {isConnected ? 'Connected' : 'Disconnected'}
                </span>
                {!isConnected && (
                    <button
                        onClick={handleReconnect}
                        className="text-xs text-brand-secondary-400 hover:text-brand-secondary-300 ml-2"
                    >
                        Reconnect
                    </button>
                )}
            </div>

            {/* Terminal container — min-h-0 is required for flex children to
                properly compute height; without it xterm's canvas and hidden
                textarea can end up at 0px, preventing keyboard focus/input.
                The click handler re-focuses the terminal when the user clicks
                anywhere in the terminal area (including the gutter/padding). */}
            <div
                ref={termRef}
                className="flex-1 min-h-0 bg-[#0d1117] pl-3 pt-2"
                onClick={() => terminalRef.current?.focus()}
            />
        </div>
    )
}
