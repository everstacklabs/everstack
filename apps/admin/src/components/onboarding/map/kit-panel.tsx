// The coding-agent kit: one panel that hands the setup to Claude Code,
// Codex or any MCP client. Pick the parts, set two variables, add the MCP
// server, paste one prompt, and watch the map light as the agent works.
import { useEffect, useId, useState } from 'react'
import { KeyRound, Plug } from 'lucide-react'
import { Button, Checkbox } from '@everstack/ui/components'
import { cn } from '@everstack/utils/functions/cn'
import { AGENT_CONNECTED, agentClientLabel } from '@/lib/onboarding-map/progress'
import {
  DOCS_FOR_AGENTS,
  KEY_PLACEHOLDER,
  KIT_ORDER,
  KIT_PARTS,
  kitEnv,
  kitPartLive,
  kitPrompt,
  MCP_CLIENTS,
  mcpCommand,
  mcpHeader,
  mcpUrl,
  oneLine,
  SDKS,
  type KitPart,
  type McpClientId,
  type SdkLang,
} from '@/lib/onboarding-map/kit'
import { useMapActions } from './map-actions'
import { Code, ErrorNote, KeyValue, maskKey, Seg, Tip, Waiting } from './parts'
import { RailFrame, RailHeader, Stuck, WhenItWorks } from './rail'

const LISTEN_KEY = 'kit'

const SDK_OPTIONS = (Object.keys(SDKS) as SdkLang[]).map((id) => ({ id, label: SDKS[id].label }))

function Section({ n, title, children }: { n: number; title: string; children: React.ReactNode }) {
  return (
    <section className="mt-5">
      <h3 className="mb-2 flex items-center gap-2.5 text-sm font-semibold text-brand-main-50">
        <span className="grid size-5 shrink-0 place-items-center rounded-full bg-brand-main-50 text-[11px] font-semibold text-brand-main-950">
          {n}
        </span>
        {title}
      </h3>
      <div className="grid gap-2">{children}</div>
    </section>
  )
}

function ProgressRow({ done, children }: { done: boolean; children: React.ReactNode }) {
  return (
    <div className="flex items-center gap-2.5 text-xs text-brand-main-100">
      <span
        aria-hidden
        className={cn(
          'size-[7px] shrink-0 rounded-full',
          done ? 'bg-[var(--es-ok)]' : 'ob-breathe bg-[var(--es-info)]',
        )}
      />
      {children}
    </div>
  )
}

export function KitPanel({
  docked,
  agentClient,
  agentsLocked,
  onClose,
}: {
  docked: boolean
  // The connected client's own name, as the server recorded it.
  agentClient: string
  agentsLocked: boolean
  onClose: () => void
}) {
  const a = useMapActions()
  const { lit, base, setupKey, createSetupKey } = a
  const [picked, setPicked] = useState<Record<KitPart, boolean>>({
    route: true,
    trace: true,
    sand: false,
    agent: false,
  })
  const [client, setClient] = useState<McpClientId>('claude')
  const [sdk, setSdk] = useState<SdkLang>('python')
  const ids = useId()

  // Opening the kit makes its key, once. If a key by this name is already
  // there from an earlier visit, its secret is gone, and making another one
  // is left to the user rather than done on every open.
  const { setupKeyExists, keysLoaded } = a
  useEffect(() => {
    if (keysLoaded && !setupKey && !setupKeyExists) void createSetupKey()
    // Only on open, and once the key list has answered.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [keysLoaded])

  const connected = lit.has(AGENT_CONNECTED)
  const clientName = agentClientLabel(agentClient)
  const live = (part: KitPart) => kitPartLive(part, lit)
  const lockedOut = (part: KitPart) => part === 'agent' && agentsLocked && !live(part)
  const todo = (part: KitPart) => picked[part] && !lockedOut(part) && !live(part)
  const shownParts = KIT_ORDER.filter((p) => live(p) || todo(p))
  const prompt = kitPrompt(base, KIT_ORDER.filter(todo))
  const command = mcpCommand(client, base)
  const listen = () => a.listen(LISTEN_KEY)
  const secret = setupKey?.secret ?? null

  return (
    <RailFrame docked={docked} label="Set up with your coding agent">
      <RailHeader eyebrow="Fastest way" title="Set up with your coding agent" onClose={onClose} />
      <p className="mt-3 text-sm text-brand-main-200">
        Give Claude Code, Codex or any MCP client everything it needs. It changes your code, acts on your
        gateway and checks its own work. The map lights as each part goes live.
      </p>

      <Section n={1} title="Pick what it sets up">
        {KIT_ORDER.map((part) => {
          const info = KIT_PARTS[part]
          const isLive = live(part)
          const off = isLive || lockedOut(part)
          const id = `${ids}-${part}`
          return (
            <label
              key={part}
              htmlFor={id}
              className={cn(
                'flex items-start gap-2.5 rounded-lg bg-brand-main-800 px-3 py-2',
                off ? 'cursor-default' : 'cursor-pointer',
              )}
            >
              <Checkbox
                id={id}
                className="mt-0.5"
                checked={isLive || (picked[part] && !lockedOut(part))}
                disabled={off}
                onCheckedChange={(v) => setPicked((prev) => ({ ...prev, [part]: v === true }))}
              />
              <span className="min-w-0">
                <span className={cn('block text-sm font-medium', off ? 'text-brand-main-200' : 'text-brand-main-50')}>
                  {info.label}
                </span>
                <span className="block text-xs text-brand-main-400">
                  {isLive
                    ? 'Already lit'
                    : lockedOut(part)
                      ? 'Add your model key first, under Route calls.'
                      : info.lights}
                </span>
              </span>
            </label>
          )
        })}
      </Section>

      <Section n={2} title="Connect it to your gateway">
        <Tip>In the terminal where you start your agent, set these two variables:</Tip>
        <Code
          shown={kitEnv(base, secret ? maskKey(secret) : null)}
          copy={kitEnv(base, secret)}
          secret={secret !== null}
          onCopied={listen}
        />
        {!secret && a.setupKeyPending && <Tip>Creating a key named Agent setup.</Tip>}
        {!secret && !a.setupKeyPending && (
          <div className="flex flex-wrap items-center gap-2">
            <Button type="button" variant="ghost" size="sm" onClick={() => void createSetupKey()}>
              <KeyRound />
              {setupKeyExists ? 'Create a new key' : 'Create key'}
            </Button>
            <Tip className="min-w-0 flex-1">
              {setupKeyExists
                ? 'You already have an Agent setup key. A secret is shown once, so use the one you saved or make a new one.'
                : `Replace ${KEY_PLACEHOLDER} with a key, or make one here.`}
            </Tip>
          </div>
        )}
        {a.setupKeyError && <ErrorNote>{a.setupKeyError}</ErrorNote>}

        <Tip className="mt-1">
          Then add the everstack MCP server, once. It lets your agent read its setup, act on your gateway
          and check its progress.
        </Tip>
        {connected ? (
          <div className="es-tone-ok flex items-center gap-2 rounded-lg bg-[var(--tone-soft)] px-2.5 py-2 text-xs text-brand-main-50">
            <Plug className="size-3 shrink-0 text-[var(--tone)]" strokeWidth={2.2} />
            {clientName} is connected to your gateway
          </div>
        ) : (
          <>
            <Seg value={client} onChange={setClient} options={MCP_CLIENTS} label="Coding agent" />
            {command ? (
              <Code shown={command} copy={oneLine(command)} onCopied={listen} />
            ) : (
              <>
                <KeyValue label="Server URL" shown={mcpUrl(base)} copy={mcpUrl(base)} onCopied={listen} />
                <KeyValue
                  label="Header"
                  shown={mcpHeader(secret ? maskKey(secret) : null)}
                  copy={mcpHeader(secret)}
                  secret={secret !== null}
                  onCopied={listen}
                />
                <Tip>Works with any client that speaks MCP over HTTP.</Tip>
              </>
            )}
            <Waiting>Waiting for your agent to connect</Waiting>
          </>
        )}
      </Section>

      <Section n={3} title="Paste the setup prompt">
        <Tip>Start your agent in your app's folder. The prompt follows what you picked in 1.</Tip>
        <Code shown={prompt} copy={prompt} copyLabel="Copy prompt" onCopied={listen} prose />
      </Section>

      <Section n={4} title="What the prompt points it at">
        <Seg value={sdk} onChange={setSdk} options={SDK_OPTIONS} label="SDK language" />
        <Code shown={SDKS[sdk].install} copy={SDKS[sdk].install} />
        <Code shown={SDKS[sdk].init} />
        <KeyValue label="Docs for agents" shown={DOCS_FOR_AGENTS} copy={DOCS_FOR_AGENTS} />
      </Section>

      <Section n={5} title="Watch it work">
        <ProgressRow done={connected}>
          {connected ? `${clientName} connected over MCP` : 'Waiting for your agent to connect'}
        </ProgressRow>
        {shownParts.map((part) => (
          <ProgressRow key={part} done={live(part)}>
            {live(part) ? KIT_PARTS[part].live : KIT_PARTS[part].label}
          </ProgressRow>
        ))}
      </Section>

      <WhenItWorks>
        your agent appears on the map with its own wire, then each part you picked lights up as its first
        real call, span or run arrives.
      </WhenItWorks>
      <Stuck
        items={[
          'Your agent does not list the everstack tools? Restart it after adding the server.',
          'The server answers 401? The two variables were not set in the terminal you started the agent from.',
          'It changed the wrong file? Tell it which file creates your model client.',
        ]}
      />
    </RailFrame>
  )
}
