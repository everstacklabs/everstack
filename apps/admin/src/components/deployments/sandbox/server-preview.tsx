import { ListEmpty } from '@/components/layout/shell/list-empty'
import { Monitor } from 'lucide-react'
import { useEffect, useRef, useState, type FormEvent } from 'react'
import { useMutation } from '@tanstack/react-query'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { QUIET_BUTTON, QUIET_ICON_BUTTON, QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import { replayBlock } from '@/lib/replay-privacy'
import { cn } from '@/lib/utils'
import { getSandboxPreviewUrl, type SandboxInstance } from '@/server/sandbox'
import { CONSOLE_META, CONSOLE_SECONDARY, ConsolePanelHeader } from './console-panel'
import { LOCALHOST_PREVIEW_HINT, canSuggestPreviewPort, comparePreviewPorts, isLocalPreviewPort, useDetectedPorts, useExposePort, useSandboxPorts } from './ports-tab'

const { Button, Input, Tooltip, TooltipProvider } = ui

const isTcp = (protocol?: string) => protocol?.toLowerCase() !== 'udp'

// The console's preview panel. Closed, it costs nothing. It opens with the
// port already filled in from what is listening; once a port is exposed it
// becomes the live page with its address, reload and open-in-new-tab.
export function ServerPreview({ instance, initialPort, onClose }: { instance: SandboxInstance; initialPort?: number; onClose: () => void }) {
  const [url, setUrl] = useState<URL>()
  const [port, setPort] = useState<number>()
  const [revision, setRevision] = useState(0)
  const [choosing, setChoosing] = useState(false)
  const { data: detected } = useDetectedPorts(instance.sessionId)
  const exposed = useSandboxPorts(instance.sessionId)
  const expose = useExposePort(instance.sessionId)

  const exposedPorts = (exposed.data ?? [])
    .filter((p) => isTcp(p.protocol))
    .map((p) => p.port)
    .sort(comparePreviewPorts)
  const listening = (detected ?? []).filter((p) => p.port > 0 && isTcp(p.protocol))
  const ports = [...new Set([...listening.map((p) => p.port), ...exposedPorts])].sort(comparePreviewPorts)

  const open = useMutation({
    mutationFn: async (target: number) => {
      if (!Number.isInteger(target) || target < 1 || target > 65535) throw new Error('Enter a port from 1 to 65535.')
      if (!exposedPorts.includes(target)) await expose.mutateAsync({ port: target, protocol: 'tcp' })
      // The gateway resolves the authenticated tenant from the request context.
      const { url } = await getSandboxPreviewUrl('', instance.id, target, 3600, true)
      const address = new URL(url)
      if (!['https:', 'http:'].includes(address.protocol) || address.origin === location.origin)
        throw new Error('Preview needs its own address, separate from this console.')
      return { address, target }
    },
    onSuccess: ({ address, target }) => { setUrl(address); setPort(target); setRevision((n) => n + 1); setChoosing(false) },
  })

  // A port that is already exposed opens straight away; exposing a new one
  // always takes a click.
  const autoOpened = useRef(false)
  useEffect(() => {
    if (autoOpened.current || exposed.isLoading) return
    autoOpened.current = true
    const target = initialPort === undefined
      ? exposedPorts.find(canSuggestPreviewPort)
      : exposedPorts.find((candidate) => candidate === initialPort)
    if (target) open.mutate(target)
  }, [exposed.isLoading]) // eslint-disable-line react-hooks/exhaustive-deps

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    open.mutate(Number(new FormData(event.currentTarget).get('port')))
  }

  const live = url && !choosing
  const suggested = initialPort ?? ports.find(canSuggestPreviewPort)
  const notePort = live ? port : suggested
  const showLocalhostHint = notePort !== undefined && isLocalPreviewPort(listening, notePort)
  const opening = open.isPending
  return (
    <section aria-label="Server preview" className="flex h-full min-h-0 flex-col">
      <ConsolePanelHeader title="Preview" onClose={onClose}>
        {live && <>
          <span {...replayBlock} className={cn('mx-2 min-w-0 flex-1 truncate font-mono text-xs', CONSOLE_SECONDARY)}>{url.host}</span>
          <button type="button" className={QUIET_BUTTON} onClick={() => setChoosing(true)}>
            Port {port}
            <Iconify.Icon icon="lucide:chevron-down" />
          </button>
          <QuietIconButton
            label="Reload"
            disabled={opening}
            icon={<Iconify.Icon icon="lucide:rotate-cw" className={cn('size-4', opening && 'motion-safe:animate-spin')} />}
            onClick={() => port && open.mutate(port)}
          />
          <TooltipProvider>
            <Tooltip content="Open in a new tab">
              <a {...replayBlock} aria-label="Open in a new tab" href={url.href} target="_blank" rel="noopener noreferrer" className={QUIET_ICON_BUTTON}>
                <Iconify.Icon icon="lucide:external-link" className="size-4" />
              </a>
            </Tooltip>
          </TooltipProvider>
          <span aria-hidden className="mx-1 h-4 w-px shrink-0 bg-[var(--es-edge-strong)]" />
        </>}
      </ConsolePanelHeader>

      {live ? (
        <>
          {showLocalhostHint && <p className={cn('px-4 py-1.5 text-xs', CONSOLE_META)}>{LOCALHOST_PREVIEW_HINT}</p>}
          <iframe
            {...replayBlock}
            key={revision}
            src={url.href}
            title="Running sandbox server"
            sandbox="allow-scripts allow-same-origin allow-forms"
            referrerPolicy="no-referrer"
            className="min-h-0 w-full flex-1 border-0 bg-white"
          />
        </>
      ) : (
        <div className="scrollbar-macos min-h-0 flex-1 space-y-5 overflow-y-auto px-4 py-4">
          <div className="space-y-1">
            <p className="text-sm font-medium text-brand-main-50">Preview a running server</p>
            <p className={cn('text-[13px] leading-5', CONSOLE_SECONDARY)}>
              {suggested && listening.some((listener) => listener.port === suggested)
                ? `Port ${suggested} is listening. It opens here on its own address.`
                : 'Enter the port your server listens on. It opens here on its own address.'}
            </p>
          </div>

          <form key={suggested} onSubmit={submit} className="space-y-1.5">
            <label htmlFor="preview-port" className={cn('block text-xs', CONSOLE_META)}>Port</label>
            <div className="flex items-center gap-2">
              <Input id="preview-port" name="port" type="number" min="1" max="65535" required defaultValue={suggested} placeholder="5173" className="h-8 w-28 font-mono text-[13px]" />
              <Button type="submit" variant="outline" size="sm" disabled={!instance.sessionId || opening || exposed.isLoading}>
                {opening ? 'Opening…' : 'Open preview'}
              </Button>
              {url && <button type="button" className={cn(QUIET_BUTTON, 'ml-auto')} onClick={() => setChoosing(false)}>Back to preview</button>}
            </div>
          </form>

          {showLocalhostHint && <p className={cn('text-xs', CONSOLE_META)}>{LOCALHOST_PREVIEW_HINT}</p>}

          {ports.length === 0 ? (
            <ListEmpty compact icon={Monitor} title="No servers listening">
              Start a server in the shell, for example <code className="font-mono text-[13px]">python3 -m http.server 8000</code>. Its port will appear here.
            </ListEmpty>
          ) : (ports.length > 1 || ports[0] !== suggested) && (
            <div className="space-y-1.5">
              <p className={cn('text-xs', CONSOLE_META)}>Listening now</p>
              <ul className="-mx-2 flex flex-col gap-0.5">
                {ports.map((value) => {
                  const process = listening.find((p) => p.port === value)?.process
                  return (
                    <li key={value}>
                      <button
                        type="button"
                        disabled={opening}
                        onClick={() => open.mutate(value)}
                        className={cn('group/row flex h-8 w-full items-center gap-2 rounded-md px-2 text-left text-[13px] outline-none transition-colors hover:bg-[var(--es-hover)] focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] disabled:opacity-50', value === port && 'bg-[var(--es-hover)]')}
                      >
                        <span className="font-mono tabular-nums text-brand-main-50">{value}</span>
                        {process && <span {...replayBlock} className={cn('truncate', CONSOLE_META)}>{process}</span>}
                        {isLocalPreviewPort(listening, value) && <span className={cn('text-xs', CONSOLE_META)} title={LOCALHOST_PREVIEW_HINT}>localhost</span>}
                        <span className={cn('ml-auto flex shrink-0 items-center gap-1 text-xs group-hover/row:text-brand-main-50', CONSOLE_META)}>
                          Open preview
                          <Iconify.Icon icon="lucide:arrow-right" className="size-3.5" />
                        </span>
                      </button>
                    </li>
                  )
                })}
              </ul>
            </div>
          )}

          {open.error && <p role="alert" className="text-[13px] text-danger">{open.error.message}</p>}
        </div>
      )}
    </section>
  )
}
