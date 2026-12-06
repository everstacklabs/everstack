import { useContext, useEffect, useRef, useState, useCallback } from 'react'
import { createPortal } from 'react-dom'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import { WebLinksAddon } from '@xterm/addon-web-links'
import { Unicode11Addon } from '@xterm/addon-unicode11'
import { Plus, SquareTerminal } from 'lucide-react'
import { Button } from '@everstack/ui/components'
import { useSandboxShell } from '@/hooks/deployments/use-sandbox'
import { cn } from '@/lib/utils'
import { ConsoleStatusSlot } from './console-panel'
import { ConsoleStatusLine, type ShellConnection } from './console-status-line'
import { TerminalPlaceholder } from './terminal-placeholder'
import { CenterState } from './console-state'
import type { SandboxInstance } from '@/server/sandbox'
import {
    TERMINAL_FONT_FAMILY,
    loadTerminalFonts,
    onTerminalFontsLoaded,
    resolveTerminalTheme,
} from './terminal-theme'
import { scrollDragsFromFrame } from './drag-scroll'
import { selectNativelyOnDrag } from './native-selection'
import '@xterm/xterm/css/xterm.css'

/** Failed tries in a row before the line stops saying the shell is fine. */
const UNREACHABLE_AFTER = 4

interface ShellTerminalProps {
    sandboxId: string
    instance: SandboxInstance
    /** The shell this terminal is attached to. A tab can hold several open at once. */
    shellSessionId: string
    /** Its number in the rail, for the status line. */
    ordinal: number
    /** Whether this is the shell on screen. The others stay connected behind it. */
    visible: boolean
    /** Output arrived while this shell was not on screen. */
    onBackgroundOutput?: () => void
    /**
     * Let go of this shell: the sandbox no longer has it. Called straight
     * away for a stale id nobody saw, and once an ended shell is off screen.
     */
    onShellEnded?: () => void
    /** Open a new shell, from this shell's "ended" view. */
    onNewShell?: () => void
    /** Another shell still running, offered by name once this one ends. */
    nextShell?: { id: string; ordinal: number }
    onSelectShell?: (shellSessionId: string) => void
    /** Shells still open besides this one, for the status line. */
    otherShells?: number
    // Optional: tell a parent once the sandbox has confirmed the shell,
    // so the rail can refresh its list. One-way notification only.
    onShellSessionResolved?: (shellSessionId: string) => void
}

export function ShellTerminal({ sandboxId, instance, shellSessionId: pinnedShellSessionId, ordinal, visible, onBackgroundOutput, onShellEnded, onNewShell, nextShell, onSelectShell, otherShells = 0, onShellSessionResolved }: ShellTerminalProps) {
    const termRef = useRef<HTMLDivElement>(null)
    const terminalRef = useRef<Terminal | null>(null)
    const fitAddonRef = useRef<FitAddon | null>(null)
    // False until xterm has opened: the placeholder stands in for the prompt.
    const [opened, setOpened] = useState(false)
    const {
        connect,
        send,
        resize,
        disconnect,
        isConnected,
        isReconnecting,
        reattached,
        isGone,
        isRecovering,
        isSessionEnded,
        reconnectAttempt,
        // Needed by the onShellSessionResolved bubble-up effect below.
        // PR #223 trimmed this destructure for the slim status panel;
        // PR #228 (rebased on top of #223) introduced the effect but
        // the rebase didn't re-add the field — textual clean merge,
        // semantic break, broken build on master.
        shellSessionId,
    } = useSandboxShell(sandboxId, { shellSessionId: pinnedShellSessionId, onShellEnded })
    const statusSlot = useContext(ConsoleStatusSlot)
    // Read inside the data handler, which outlives any one render.
    const visibleRef = useRef(visible)
    const onBackgroundOutputRef = useRef(onBackgroundOutput)
    useEffect(() => {
        visibleRef.current = visible
        onBackgroundOutputRef.current = onBackgroundOutput
    })
    // Coming back on screen: take the keyboard and refit, since the
    // layout may have changed while this shell was behind another.
    useEffect(() => {
        if (!visible) return
        const terminal = terminalRef.current
        if (!terminal?.element) return
        try { fitAddonRef.current?.fit() } catch { /* not laid out yet; the resize observer refits */ }
        terminal.focus()
    }, [visible])

    // The hook auto-reconnects on drop with exponential backoff and
    // preserves the persistent shell session, so the manual button
    // mostly exists as an escape hatch when the user explicitly
    // wants a fresh attempt without waiting out the backoff. We keep
    // the xterm buffer untouched so reconnect feels seamless: the
    // server replays scrollback via tmux when the new attach lands.
    const writeOutput = useCallback((data: string) => {
        terminalRef.current?.write(data)
        if (!visibleRef.current) onBackgroundOutputRef.current?.()
    }, [])
    const handleReconnect = useCallback(() => {
        disconnect()
        // No inline marker — the status panel shows Reconnecting /
        // Connected as it transitions. See the connect() block below
        // for the rationale on keeping xterm purely user-content.
        setTimeout(() => {
            connect(writeOutput)
            terminalRef.current?.focus()
        }, 200)
    }, [connect, disconnect, writeOutput])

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

        // Follow the app's light/dark switch.
        const themeObserver = new MutationObserver(() => {
            terminal.options.theme = resolveTerminalTheme(host)
        })
        themeObserver.observe(document.documentElement, {
            attributes: true,
            attributeFilter: ['data-theme', 'class'],
        })

        // Handle container resize
        let attached = false
        const fitVisibleTerminal = () => {
            if (!terminal.element || !host.clientWidth || !host.clientHeight) return
            fitAddon.fit()
            if (!attached) {
                attached = true
                connect(writeOutput)
                if (visibleRef.current) terminal.focus()
            }
        }
        const observer = new ResizeObserver(fitVisibleTerminal)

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
                if (host.clientWidth && host.clientHeight) fitAddon.fit()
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
            // A selection drag scrolls only once it leaves the padded frame,
            // not as soon as it crosses into the gutter around the grid.
            scrollDragsFromFrame(terminal, host.parentElement ?? host)
            // tmux tracks the mouse for wheel scrolling; drags still select in the page.
            selectNativelyOnDrag(terminal)
            setOpened(true)
            observer.observe(host)
            fitVisibleTerminal()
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
    const attachedOnce = useRef(false)
    useEffect(() => {
        if (!isConnected) return
        attachedOnce.current = true
        const term = terminalRef.current
        if (!term) return
        if (term.rows <= 0 || term.cols <= 0) return
        resize(term.rows, term.cols)
    }, [isConnected, resize])

    // An ended shell has nothing left to show once it is off screen: let it
    // go, so its tile leaves the rail. While on screen it stays, saying it
    // ended, until a new shell or another one is picked.
    const onShellEndedRef = useRef(onShellEnded)
    useEffect(() => { onShellEndedRef.current = onShellEnded })
    useEffect(() => {
        if (isSessionEnded && !visible) onShellEndedRef.current?.()
    }, [isSessionEnded, visible])

    const state: ShellConnection = isSessionEnded ? 'ended'
        : isGone ? 'gone'
        : isConnected ? 'connected'
        : isRecovering ? 'restarting'
        : isReconnecting ? (reconnectAttempt > UNREACHABLE_AFTER ? 'unreachable' : 'reconnecting')
        : 'disconnected'
    // Before the first attach there is nothing to dim; after it, a dropped
    // shell keeps its output on screen, set back until input works again.
    const stale = opened && attachedOnce.current && state !== 'connected'

    const statusLine = <ConsoleStatusLine instance={instance} ordinal={ordinal} state={state} resumed={isConnected && reattached} otherShells={otherShells} onReconnect={handleReconnect} />

    return (
        <div className={cn('flex h-full min-w-0 flex-col bg-[var(--term-bg)]', !visible && 'hidden')}>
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
                className="relative min-h-0 min-w-0 flex-1 overflow-hidden py-3 pr-3 pl-5"
                onClick={() => terminalRef.current?.focus()}
            >
                <div ref={termRef} className={cn('h-full w-full transition-opacity duration-150', stale && 'opacity-50')} />
                {!opened && <TerminalPlaceholder />}
                {isSessionEnded && (
                    <CenterState
                        className="absolute inset-0 z-[1]"
                        icon={<SquareTerminal aria-hidden className="size-6" />}
                        title={`Shell ${ordinal} has ended`}
                        actions={<>
                            {onNewShell && <Button size="sm" variant="outline" onClick={onNewShell}><Plus aria-hidden className="size-3.5" />New shell</Button>}
                            {nextShell && onSelectShell && <Button size="sm" variant="outline" onClick={() => onSelectShell(nextShell.id)}>Attach Shell {nextShell.ordinal}</Button>}
                        </>}
                    >
                        It ended here or in another window. The sandbox is still started.
                    </CenterState>
                )}
            </div>
            {/* One status line for the console: the shell on screen draws it,
                in the console's full-width slot when there is one. */}
            {visible && (statusSlot === undefined ? statusLine : statusSlot && createPortal(statusLine, statusSlot))}
        </div>
    )
}
