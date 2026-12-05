import { useEffect, useRef, useCallback } from 'react'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import { WebLinksAddon } from '@xterm/addon-web-links'
import { Unicode11Addon } from '@xterm/addon-unicode11'
import { useSandboxShell } from '@/hooks/deployments/use-sandbox'
import { ShellStatusPanel } from './shell-status-panel'
import {
    TERMINAL_FONT_FAMILY,
    loadTerminalFonts,
    onTerminalFontsLoaded,
    resolveTerminalTheme,
} from './terminal-theme'
import '@xterm/xterm/css/xterm.css'

interface ShellTerminalProps {
    sandboxId: string
    // Optional: bubble the actually-attached shell session id up to a
    // parent (used by the multi-tab strip to highlight the correct
    // tab after the gateway assigns an id on a fresh "+ New shell"
    // attach). Don't use this to drive the terminal's key — that
    // would cause a remount loop. It's a one-way notification.
    onShellSessionResolved?: (shellSessionId: string) => void
}

export function ShellTerminal({ sandboxId, onShellSessionResolved }: ShellTerminalProps) {
    const termRef = useRef<HTMLDivElement>(null)
    const terminalRef = useRef<Terminal | null>(null)
    const fitAddonRef = useRef<FitAddon | null>(null)
    const {
        connect,
        send,
        resize,
        disconnect,
        isConnected,
        isReconnecting,
        isGone,
        isRecovering,
        // Needed by the onShellSessionResolved bubble-up effect below.
        // PR #223 trimmed this destructure for the slim status panel;
        // PR #228 (rebased on top of #223) introduced the effect but
        // the rebase didn't re-add the field — textual clean merge,
        // semantic break, broken build on master.
        shellSessionId,
    } = useSandboxShell(sandboxId)

    // The hook auto-reconnects on drop with exponential backoff and
    // preserves the persistent shell session, so the manual button
    // mostly exists as an escape hatch when the user explicitly
    // wants a fresh attempt without waiting out the backoff. We keep
    // the xterm buffer untouched so reconnect feels seamless: the
    // server replays scrollback via tmux when the new attach lands.
    const handleReconnect = useCallback(() => {
        disconnect()
        // No inline marker — the status panel shows Reconnecting /
        // Connected as it transitions. See the connect() block below
        // for the rationale on keeping xterm purely user-content.
        setTimeout(() => {
            connect((data) => terminalRef.current?.write(data))
            terminalRef.current?.focus()
        }, 200)
    }, [connect, disconnect])

    // Bubble the connected session id up to a parent on every change.
    // Skip when empty — that means "not yet resolved" and the parent
    // already knows that (it's how the empty-string sentinel works).
    // Stash the callback in a ref so a parent that passes an inline
    // lambda doesn't retrigger the effect on every render.
    const onShellSessionResolvedRef = useRef(onShellSessionResolved)
    useEffect(() => {
        onShellSessionResolvedRef.current = onShellSessionResolved
    })
    useEffect(() => {
        if (shellSessionId) {
            onShellSessionResolvedRef.current?.(shellSessionId)
        }
    }, [shellSessionId])

    useEffect(() => {
        const host = termRef.current
        if (!host) return

        // Colours come from the app theme (terminal-theme.ts); no banner is
        // written into the buffer, so the first thing on screen is the shell.
        const terminal = new Terminal({
            cursorBlink: true,
            fontSize: 13,
            lineHeight: 1.2,
            fontFamily: TERMINAL_FONT_FAMILY,
            // The palette has distinct bold weights but only two bright
            // tones; keep bold text in its own colour (the prompt's blue path).
            drawBoldTextInBrightColors: false,
            theme: resolveTerminalTheme(host),
            // Programs pick their own fg/bg pairs (dircolors paints
            // world-writable dirs blue on green). xterm nudges the
            // foreground until each pair reads at WCAG AA.
            minimumContrastRatio: 4.5,
            scrollback: 5000,
            // The unicode addon below is a "proposed" API in xterm 6.
            allowProposedApi: true,
        })

        const fitAddon = new FitAddon()
        const webLinksAddon = new WebLinksAddon()
        terminal.loadAddon(fitAddon)
        terminal.loadAddon(webLinksAddon)
        // Unicode 11 widths: emoji take two cells, as they do in the
        // sandbox's own wcwidth, so the cursor stays where the shell thinks.
        terminal.loadAddon(new Unicode11Addon())
        terminal.unicode.activeVersion = '11'

        terminalRef.current = terminal
        fitAddonRef.current = fitAddon

        // Forward terminal input to WebSocket
        terminal.onData((data) => send(data))
        terminal.onResize(({ rows, cols }) => resize(rows, cols))

        // Connect WebSocket. We deliberately do NOT write a
        // "[connection dropped]" line into the xterm buffer on close
        // anymore — the status panel above the terminal already shows
        // Connected / Reconnecting… / Disconnected as the source of
        // truth, and an inline write that doesn't get cleared on
        // reconnect produces the worst-of-both-worlds confusion where
        // the panel says "Connected" but the terminal body still
        // displays stale "[connection dropped]" text.
        //
        // The actual "send my geometry so tmux redraws on attach"
        // handshake is driven by a separate effect below, keyed on
        // isConnected. Output that arrives before open() is buffered by
        // xterm and drawn once it opens.
        connect((data) => terminal.write(data))

        // Follow the app's light/dark switch.
        const themeObserver = new MutationObserver(() => {
            terminal.options.theme = resolveTerminalTheme(host)
        })
        themeObserver.observe(document.documentElement, {
            attributes: true,
            attributeFilter: ['data-theme', 'class'],
        })

        // Handle container resize
        const observer = new ResizeObserver(() => {
            if (!terminal.element) return
            try {
                fitAddon.fit()
            } catch {
                // ignore fit errors during unmount
            }
        })

        // xterm measures its cell and caches per-glyph widths from the
        // fonts it sees at open time. When a font lands later (slow network,
        // or the extra symbol font fetched on first use), changing the
        // fontFamily option is the public way to make it re-measure; the
        // two spellings are the same font stack.
        let fontSpelling = 0
        const stopFontWatch = onTerminalFontsLoaded(() => {
            if (!terminal.element) return
            fontSpelling ^= 1
            terminal.options.fontFamily = TERMINAL_FONT_FAMILY + (fontSpelling ? ' ' : '')
            try {
                fitAddon.fit()
            } catch {
                // ignore fit errors during unmount
            }
        })

        // Open only once Geist Mono and the icon font are in: xterm sizes
        // its cell grid from the font at open time.
        let disposed = false
        void loadTerminalFonts().then(() => {
            if (disposed) return
            terminal.open(host)
            observer.observe(host)
            // Delay the initial fit until after the browser has computed layout.
            // Use double-rAF: the first frame may still have pending flex/grid
            // layout calculations; the second frame ensures the container has its
            // final dimensions so fit() computes correct rows/cols and the hidden
            // textarea is properly sized for keyboard focus.
            requestAnimationFrame(() => {
                requestAnimationFrame(() => {
                    if (disposed) return
                    try {
                        fitAddon.fit()
                    } catch {
                        // container may still have 0 dimensions; ResizeObserver will retry
                    }
                    terminal.focus()
                })
            })
        })

        return () => {
            disposed = true
            stopFontWatch()
            themeObserver.disconnect()
            observer.disconnect()
            terminal.dispose()
            disconnect()
            terminalRef.current = null
            fitAddonRef.current = null
        }
    }, [sandboxId]) // eslint-disable-line react-hooks/exhaustive-deps

    // Every time the WebSocket transitions to connected — initial
    // attach, auto-reconnect after a drop, or a fresh attach after
    // remount — push the current terminal geometry to the server.
    // Without this, a reattach to an idle tmux pane sits blank
    // because tmux is waiting for the new client's size before
    // redrawing, and the pane has no output of its own to send. The
    // previous "resize on first data" path silently failed in that
    // exact case (the most common one for reattach!).
    //
    // The resize itself drives the redraw: tmux receives SIGWINCH,
    // redraws its pane buffer at the new size, and broadcasts the
    // ANSI sequence to the just-attached client. No synthetic input
    // needed — sending Ctrl-L or similar would be intrusive for
    // users mid-vim / mid-cat / mid-anything-interactive.
    useEffect(() => {
        if (!isConnected) return
        const term = terminalRef.current
        if (!term) return
        if (term.rows <= 0 || term.cols <= 0) return
        resize(term.rows, term.cols)
    }, [isConnected, resize])

    return (
        <div className="flex flex-col h-full">
            <ShellStatusPanel
                isConnected={isConnected}
                isReconnecting={isReconnecting}
                isGone={isGone}
                isRecovering={isRecovering}
                onReconnect={handleReconnect}
            />

            {/* Terminal container. The padding lives on this WRAPPER, not
                on the xterm target: FitAddon measures its target element
                to compute rows/cols, and padding on that element made it
                overcount, clipping the bottom lines and breaking
                scroll-to-bottom. The inner div is a clean, full-size
                surface xterm owns; min-h-0 lets the flex child shrink so
                the xterm viewport gets a real height (and thus a working
                scrollbar / wheel scroll through the 5000-line scrollback).
                The click handler re-focuses the terminal anywhere in the
                area, including the padding gutter. */}
            <div
                className="flex-1 min-h-0 bg-[var(--term-bg)] px-4 py-3 overflow-hidden"
                onClick={() => terminalRef.current?.focus()}
            >
                <div ref={termRef} className="h-full w-full" />
            </div>
        </div>
    )
}
