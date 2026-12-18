import { useEffect, useRef, useState, type MouseEvent } from 'react'
import { Button, Input } from '@everstack/ui/components'
import { ArrowDown, ArrowUp, Monitor, MousePointer2, ZoomIn, ZoomOut } from 'lucide-react'
import { QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import { replayBlock } from '@/lib/replay-privacy'
import { sandboxRPC, type SandboxInstance } from '@/server/sandbox'
import { ConsolePanelHeader, CONSOLE_SECONDARY } from './console-panel'

type DesktopResponse = {
  status?: string
  image?: string
  format?: string
  controlToken?: string
  controlExpiresAt?: string
}

type Session = {
  abort: AbortController
  token?: string
  expires: number
  sending: boolean
  timer?: number
}

export function desktopEnabled(instance: SandboxInstance | undefined) {
  return instance?.config?.computer_use === true || instance?.config?.computerUse === true
}

function desktop(id: string, op: string, params: Record<string, unknown> = {}, signal?: AbortSignal) {
  return sandboxRPC<unknown, DesktopResponse>('ComputerUse', { sandboxId: id, op, ...params }, undefined, signal)
}

// This is a best effort when navigating away. The gateway also expires the
// lease without a client heartbeat, including after a crash or a network loss.
function relinquish(id: string, session: Session) {
  const controlToken = session.token
  session.token = undefined
  session.expires = 0
  if (controlToken) void desktop(id, 'control/release', { controlToken }).catch(() => {})
}

export function DesktopPanel({ sandboxId, onClose }: { sandboxId: string; onClose: () => void }) {
  const [open, setOpen] = useState(false)
  const [frame, setFrame] = useState('')
  const [fullSize, setFullSize] = useState(false)
  const [notice, setNotice] = useState('')
  const [seconds, setSeconds] = useState(0)
  const [busy, setBusy] = useState(false)
  const [text, setText] = useState('')
  const session = useRef<Session | null>(null)

  useEffect(() => {
    if (!open) return
    const current: Session = { abort: new AbortController(), expires: 0, sending: false }
    const { signal } = current.abort
    session.current = current
    const stop = () => {
      current.abort.abort()
      window.clearTimeout(current.timer)
      relinquish(sandboxId, current)
      session.current = null
    }
    const disconnect = () => {
      stop()
      setOpen(false)
      setFullSize(false)
      setBusy(false)
      setFrame('')
      setSeconds(0)
      setText('')
      setNotice('')
    }
    const onVisibility = () => { if (document.hidden) disconnect() }
    const poll = async (first: boolean) => {
      if (signal.aborted) return
      try {
        if (first) {
          const state = await desktop(sandboxId, 'desktop/status', {}, signal)
          if (signal.aborted) return
          if (state.status === 'stopped') {
            await desktop(sandboxId, 'desktop/start', {}, signal)
          } else if (state.status !== 'ready') {
            throw new Error('Unsupported desktop')
          }
        }
        if (signal.aborted) return
        const result = await desktop(sandboxId, 'screenshot', { format: 'jpeg', quality: 80 }, signal)
        if (signal.aborted) return
        if (result.format !== 'jpeg' || !result.image) throw new Error('Missing frame')
        setFrame(`data:image/jpeg;base64,${result.image}`)
        current.timer = window.setTimeout(() => void poll(false), 1250)
      } catch {
        if (!signal.aborted) {
          disconnect()
          setNotice('Could not display the screen. Check that this sandbox is running and its image supports the desktop.')
        }
      }
    }
    window.addEventListener('blur', disconnect)
    window.addEventListener('pagehide', disconnect)
    document.addEventListener('visibilitychange', onVisibility)
    const clock = window.setInterval(() => {
      if (!current.token) return
      const left = Math.max(0, Math.ceil((current.expires - Date.now()) / 1000))
      setSeconds(left)
      if (!left) {
        relinquish(sandboxId, current)
        setText('')
        setNotice('Control expired. You can take control again.')
      }
    }, 500)
    void poll(true)
    return () => {
      stop()
      window.clearInterval(clock)
      window.removeEventListener('blur', disconnect)
      window.removeEventListener('pagehide', disconnect)
      document.removeEventListener('visibilitychange', onVisibility)
    }
  }, [open, sandboxId])

  const send = async (op: string, args: Record<string, unknown> = {}) => {
    const current = session.current
    if (!current || current.sending) return
    const acquire = op === 'control/acquire'
    const renew = op === 'control/renew'
    if (!acquire && (!current.token || current.expires <= Date.now())) return
    const { signal } = current.abort
    current.sending = true
    setBusy(true)
    setNotice('')
    try {
      const result = await desktop(sandboxId, op, { ...args, controlToken: current.token }, signal)
      if (signal.aborted) {
        if (result.controlToken) void desktop(sandboxId, 'control/release', { controlToken: result.controlToken }).catch(() => {})
        return
      }
      if (acquire || renew) {
        const deadline = Date.parse(result.controlExpiresAt ?? '')
        if (!Number.isFinite(deadline) || deadline <= Date.now() || !(result.controlToken ?? current.token)) throw new Error('Invalid lease')
        current.token = result.controlToken ?? current.token
        current.expires = Math.min(deadline, Date.now() + 60_000)
        setSeconds(Math.ceil((current.expires - Date.now()) / 1000))
      }
      if (op === 'control/release') {
        current.token = undefined
        current.expires = 0
        setSeconds(0)
        setText('')
      }
      if (op === 'keyboard/type') setText('')
    } catch {
      if (!signal.aborted) {
        relinquish(sandboxId, current)
        setSeconds(0)
        setText('')
        setNotice(acquire
          ? 'Could not take control. Another session may have it. Try again in a minute.'
          : 'Control interrupted. Check the screen before trying again.')
      }
    } finally {
      current.sending = false
      if (!signal.aborted) setBusy(false)
    }
  }

  const click = (event: MouseEvent<HTMLImageElement>, button: 'left' | 'right') => {
    event.preventDefault()
    const img = event.currentTarget
    const bounds = img.getBoundingClientRect()
    if (!seconds || !img.naturalWidth || !bounds.width || !bounds.height) return
    const x = Math.max(0, Math.min(img.naturalWidth - 1, Math.floor((event.clientX - bounds.left) * img.naturalWidth / bounds.width)))
    const y = Math.max(0, Math.min(img.naturalHeight - 1, Math.floor((event.clientY - bounds.top) * img.naturalHeight / bounds.height)))
    void send('mouse/click', { x, y, button })
  }

  return (
    <>
      <ConsolePanelHeader title="Desktop" onClose={onClose}>
        {frame && <span className={`mr-2 text-xs tabular-nums ${CONSOLE_SECONDARY}`}>{seconds ? `Control · ${seconds}s` : 'View only'}</span>}
        {frame && <QuietIconButton label={fullSize ? 'Fit to panel' : 'View at full size'} pressed={fullSize}
          icon={fullSize ? <ZoomOut aria-hidden className="size-4" /> : <ZoomIn aria-hidden className="size-4" />}
          onClick={() => setFullSize(!fullSize)} />}
      </ConsolePanelHeader>
      <div {...replayBlock} className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto p-3 text-[13px]">
        {!frame ? (
          <div className="mx-auto my-auto flex max-w-sm flex-col items-center gap-3 px-2 py-6 text-center">
            <div className="es-raised grid size-10 place-items-center rounded-xl"><Monitor aria-hidden className="size-4" /></div>
            <h3 className="font-medium text-brand-main-50">{open ? 'Opening desktop…' : 'Sandbox desktop'}</h3>
            <p className={CONSOLE_SECONDARY}>View the current screen or take control for a minute. Save files in /workspace before the sandbox sleeps. Open windows do not carry over to a new start.</p>
            {!open && <Button variant="outline" size="sm" onClick={() => { setNotice(''); setOpen(true) }}>Open desktop</Button>}
          </div>
        ) : <>
          {/* Render at its own aspect ratio so the pointer maps to exact guest pixels. */}
          <div className={`shrink-0 overflow-auto rounded-md ${fullSize ? 'max-h-[55dvh] overscroll-contain' : ''}`}>
            <img alt="Current sandbox desktop" draggable={false} src={frame}
              className={`block h-auto ${fullSize ? 'w-auto max-w-none' : 'w-full'} ${seconds ? 'cursor-crosshair' : ''}`}
              onClick={(e) => click(e, 'left')} onContextMenu={(e) => click(e, 'right')} />
          </div>
          <div className="flex flex-wrap items-center gap-2">
            {seconds ? <>
              <Button disabled={busy} size="sm" variant="outline" onClick={() => void send('control/release')}>Release control</Button>
              <Button disabled={busy} size="sm" variant="ghost" onClick={() => void send('control/renew')}>Extend to 60s</Button>
            </> : <Button disabled={busy} size="sm" variant="outline" onClick={() => void send('control/acquire')}>
              <MousePointer2 aria-hidden className="size-3.5" />Take control
            </Button>}
          </div>
          {seconds > 0 && <>
            <form className="flex items-center gap-2" onSubmit={(e) => { e.preventDefault(); if (text) void send('keyboard/type', { text }) }}>
              <Input aria-label="Text to type" placeholder="Text to type" className="min-w-0 flex-1" autoComplete="off" spellCheck={false}
                disabled={busy} maxLength={512} value={text} onChange={(e) => setText(e.target.value)} />
              <Button type="submit" size="sm" variant="outline" disabled={busy || !text}>Type</Button>
            </form>
            <div className="flex flex-wrap gap-1.5">
              {Object.entries({ Return: 'Enter', Tab: 'Tab', Escape: 'Esc', BackSpace: 'Backspace', 'ctrl+c': 'Ctrl+C' }).map(([key, label]) => (
                <Button key={key} disabled={busy} size="sm" variant="outline" onClick={() => void send('keyboard/key', { key })}>{label}</Button>
              ))}
              <Button aria-label="Scroll up" disabled={busy} size="sm" variant="outline" onClick={() => void send('mouse/scroll', { x: 720, y: 450, direction: 'up', amount: 3 })}>
                <ArrowUp aria-hidden className="size-3.5" />
              </Button>
              <Button aria-label="Scroll down" disabled={busy} size="sm" variant="outline" onClick={() => void send('mouse/scroll', { x: 720, y: 450, direction: 'down', amount: 3 })}>
                <ArrowDown aria-hidden className="size-3.5" />
              </Button>
            </div>
          </>}
          <p className={`text-xs leading-5 ${CONSOLE_SECONDARY}`}>
            {seconds
              ? 'Click the screen to focus a window. Other desktop input pauses while you have control. Shell commands appear in Logs. Avoid typing secrets.'
              : 'Viewing alone does not prevent idle sleep. Leaving this window closes the viewer and releases control.'}
          </p>
        </>}
        {notice && <p role="status" className="text-xs leading-5 text-brand-main-200">{notice}</p>}
      </div>
    </>
  )
}
