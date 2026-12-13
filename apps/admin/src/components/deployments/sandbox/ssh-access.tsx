/**
 * SSH access to one sandbox: the command to connect with, and short-lived
 * tokens for it. Shown on the sandbox's Settings page and in the Console's
 * SSH dialog.
 */
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { KeyRound } from 'lucide-react'
import { useEffect, useState, type ReactNode } from 'react'
import {
  useCreateSandboxSSHToken,
  useRevokeSandboxSSHToken,
  useSandboxSSHInfo,
  useSandboxSSHTokens,
} from '@/hooks/deployments/use-sandbox-ssh'
import { QRCodeSVG } from '@rc-component/qrcode'
import { toast } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { ui } from '@everstack/ui'
import { usePermissions } from '@/hooks/auth/use-permissions'
import { ConsoleConfirm } from './console-panel'
import { SETTINGS_LINK, SettingsCard, SettingsRow, friendlyTime } from './settings-rows'
import { parseSSHCommandParts, sshQRTarget, type SSHHandoff } from './ssh-handoff'
import { replayBlock } from '@/lib/replay-privacy'

const { Button, Input, Label, Dialog, DialogContent, DialogHeader, DialogTitle } = ui

/**
 * The Settings card: how to connect and how many tokens are out. Creating
 * and revoking tokens happen in the same panel the Console's SSH dialog uses.
 */
export function SSHCard({ sandboxId, running }: { sandboxId: string; running: boolean }) {
  const { sshInfo, isLoading, canEdit, copied, copyText, keyBasedEnabled, connStr, activeTokens } = useSSHAccess(sandboxId, running)
  const [open, setOpen] = useState(false)
  const lastUsed = activeTokens
    .map((token) => token.lastUsedAt)
    .filter((value): value is string => !!value)
    .sort()
    .at(-1)
  let headline: ReactNode
  let sub: ReactNode
  if (!running) {
    headline = 'Available while running'
    sub = 'Start the sandbox to connect or make a token.'
  } else if (isLoading) {
    headline = 'Loading…'
  } else if (!sshInfo) {
    headline = 'Unavailable'
    sub = 'SSH is not available for this sandbox.'
  } else {
    headline = activeTokens.length === 0 ? 'No active tokens' : `${activeTokens.length} active ${activeTokens.length === 1 ? 'token' : 'tokens'}`
    sub = lastUsed ? `Last used ${formatTokenTime(lastUsed)}` : keyBasedEnabled ? 'Connect with the SSH keys on your account.' : undefined
  }
  const ready = running && !!sshInfo
  return (
    <SettingsCard
      id="ssh"
      title="SSH access"
      info="Connect from your own terminal or editor with the keys on your account, or with a temporary token for a short session."
      action={ready && canEdit && <Button size="sm" variant="outline" onClick={() => setOpen(true)}>New token</Button>}
      headline={headline}
      sub={sub}
    >
      {ready && (
        <>
          {keyBasedEnabled ? (
            <SettingsRow label={<code className="font-mono text-xs break-all text-brand-main-100">{connStr}</code>}>
              <Button size="sm" variant="outline" onClick={() => copyText(connStr, 'SSH command copied')}>{copied ? 'Copied' : 'Copy'}</Button>
            </SettingsRow>
          ) : (
            <SettingsRow label="Your SSH key" detail={sshDisabledMessage(sshInfo?.disabledReason, 'Add an SSH key to your account to connect with it.')} />
          )}
          <SettingsRow label="Tokens">
            <button type="button" className={SETTINGS_LINK} onClick={() => setOpen(true)}>Manage</button>
          </SettingsRow>
        </>
      )}
      <SSHAccessDialog sandboxId={sandboxId} enabled={running} open={open} onOpenChange={setOpen} />
    </SettingsCard>
  )
}

export function SSHAccessDialog({ sandboxId, enabled, open, onOpenChange }: {
  sandboxId: string
  enabled: boolean
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        aria-describedby={undefined}
        className="flex max-h-[calc(100dvh-2rem)] flex-col overflow-hidden p-0"
      >
        <DialogHeader className="shrink-0 px-4 pt-4">
          <DialogTitle>SSH access</DialogTitle>
        </DialogHeader>
        <div className="min-h-0 overflow-y-auto overscroll-y-contain px-4 pb-4 scrollbar-macos">
          {open && <SSHAccessPanel key={sandboxId} sandboxId={sandboxId} enabled={enabled} />}
        </div>
      </DialogContent>
    </Dialog>
  )
}

/** SSH state and actions for one sandbox; the dialog and Settings both use it. */
export function useSSHAccess(sandboxId: string, enabled: boolean) {
  const { data: sshInfo, isLoading } = useSandboxSSHInfo(
    enabled ? sandboxId : undefined,
  )
  const { data: tokenData, isLoading: tokensLoading } = useSandboxSSHTokens(
    enabled ? sandboxId : undefined,
  )
  const createToken = useCreateSandboxSSHToken()
  const revokeToken = useRevokeSandboxSSHToken()
  const canEdit = usePermissions().can('resource:edit')
  const [revoking, setRevoking] = useState<string>()
  const [expiresInMinutes, setExpiresInMinutes] = useState(60)
  const [createdCommand, setCreatedCommand] = useState('')
  const [createdToken, setCreatedToken] = useState('')
  const [createdTokenId, setCreatedTokenId] = useState('')
  const [createdTokenExpiresAt, setCreatedTokenExpiresAt] = useState('')
  const [copied, setCopied] = useState(false)
  const [now, setNow] = useState(() => Date.now())

  useEffect(() => {
    const nextExpiry = (tokenData?.tokens ?? [])
      .filter((token) => !token.revokedAt)
      .map((token) => Date.parse(token.expiresAt ?? ''))
      .concat(Date.parse(createdTokenExpiresAt))
      .filter((expiresAt) => Number.isFinite(expiresAt) && expiresAt > now)
      .sort((a, b) => a - b)[0]
    if (!nextExpiry) return

    const timeout = window.setTimeout(
      () => setNow(Date.now()),
      Math.max(0, nextExpiry - Date.now() + 1000),
    )
    return () => window.clearTimeout(timeout)
  }, [createdTokenExpiresAt, tokenData?.tokens, now])

  useEffect(() => {
    if (!createdTokenId) return
    const listedToken = tokenData?.tokens?.find(
      (token) => token.id === createdTokenId,
    )
    // The list may still be the snapshot from before creation. Revoked
    // tokens carry revokedAt until expiry.
    const createdTokenInactive =
      isTokenExpired(createdTokenExpiresAt, now) ||
      !!listedToken?.revokedAt || isTokenExpired(listedToken?.expiresAt, now)
    if (!createdTokenInactive) return
    setCreatedCommand('')
    setCreatedToken('')
    setCreatedTokenId('')
    setCreatedTokenExpiresAt('')
  }, [createdTokenExpiresAt, createdTokenId, now, tokenData?.tokens])

  const keyBasedEnabled = !!sshInfo?.enabled
  const temporaryTokensEnabled =
    keyBasedEnabled || isKeyBasedOnlySSHBlock(sshInfo?.disabledReason)
  const connStr = sshInfo && keyBasedEnabled ? formatSafeSSHCommand(sshInfo) : ''

  const copyText = (text: string, message = 'Copied to clipboard') => {
    navigator.clipboard.writeText(text)
    setCopied(true)
    toast.success(message)
    setTimeout(() => setCopied(false), 2000)
  }

  const handleCreateToken = () => {
    createToken.mutate(
      { sandboxId, expiresInMinutes },
      {
        onSuccess: (data) => {
          setCreatedCommand(data.connectionString)
          setCreatedToken(data.rawToken)
          setCreatedTokenId(data.token.id)
          setCreatedTokenExpiresAt(data.token.expiresAt ?? '')
          setNow(Date.now())
          toast.success('Temporary SSH token created')
        },
        onError: (err) =>
          toast.error(`Failed to create SSH token: ${err.message}`),
      },
    )
  }

  const activeTokens =
    tokenData?.tokens?.filter(
      (token) => !token.revokedAt && !isTokenExpired(token.expiresAt, now),
    ) ?? []

  const clearCreated = () => {
    setCreatedCommand('')
    setCreatedToken('')
    setCreatedTokenId('')
    setCreatedTokenExpiresAt('')
  }


  const confirmRevoke = () => {
    const tokenId = revoking
    if (!tokenId) return
    revokeToken.mutate(
      { sandboxId, tokenId },
      {
        onSuccess: () => {
          if (createdTokenId === tokenId) clearCreated()
          setRevoking(undefined)
          toast.success('SSH token revoked')
        },
        onError: (err) => {
          setRevoking(undefined)
          toast.error(`Failed to revoke token: ${err.message}`)
        },
      },
    )
  }

  return {
    sshInfo, isLoading, tokensLoading, canEdit, copied, copyText,
    keyBasedEnabled, temporaryTokensEnabled, connStr,
    expiresInMinutes, setExpiresInMinutes, createToken, handleCreateToken,
    createdCommand, createdToken, createdTokenExpiresAt, activeTokens,
    revoking, setRevoking, revokeToken, confirmRevoke,
  }
}

export function SSHAccessPanel({
  sandboxId,
  enabled,
}: {
  sandboxId: string
  enabled: boolean
}) {
  const {
    sshInfo, isLoading, tokensLoading, canEdit, copied, copyText,
    keyBasedEnabled, temporaryTokensEnabled, connStr,
    expiresInMinutes, setExpiresInMinutes, createToken, handleCreateToken,
    createdCommand, createdToken, createdTokenExpiresAt, activeTokens,
    revoking, setRevoking, revokeToken, confirmRevoke,
  } = useSSHAccess(sandboxId, enabled)

  if (!enabled) {
    return <p className={QUIET}>SSH unlocks when the sandbox is running.</p>
  }

  if (isLoading) {
    return <p className={QUIET}>Loading SSH access…</p>
  }

  if (!sshInfo) {
    return <p className={QUIET}>SSH is unavailable for this sandbox.</p>
  }

  const keyParts = keyBasedEnabled ? parseSSHCommandParts(connStr) : null
  const keyHandoff: SSHHandoff | null = keyParts
    ? { ...keyParts, name: sshInfo.name }
    : null
  const tokenParts = createdToken ? parseSSHCommandParts(createdCommand) : null
  const tokenHandoff: SSHHandoff | null = tokenParts
    ? {
        ...tokenParts,
        token: createdToken,
        expiresAt: createdTokenExpiresAt,
        name: sshInfo.name,
      }
    : null

  return (
    // min-w-0: inside a dialog this is a grid item, which otherwise grows to
    // fit the longest command and pushes the body past the dialog's edge.
    <div className="min-w-0 divide-y divide-[var(--es-edge)] [&>section]:py-4 [&>section:first-child]:pt-0 [&>section:last-child]:pb-0">
      <section className="space-y-2.5">
        <SectionHeading
          title="Your SSH key"
          hint="Connect with the keys registered to your account."
        />
        {keyBasedEnabled ? (
          <CopyField
            value={connStr}
            label="Copy SSH command"
            onCopy={() => copyText(connStr, 'SSH command copied')}
            copied={copied}
          />
        ) : (
          <p className={QUIET}>
            {sshDisabledMessage(sshInfo.disabledReason, 'Add an SSH key to your account to connect with it.')}
          </p>
        )}
        {keyHandoff && <ConnectFromPhone key={connStr} handoff={keyHandoff} />}
      </section>

      <section className="space-y-2.5">
        <SectionHeading
          title="Temporary token"
          hint="Create a short-lived token to connect without an SSH key."
        />
        {temporaryTokensEnabled ? (
          <div className="flex items-end gap-2">
            <div className="w-32 space-y-1.5">
              <Label
                htmlFor={`ssh-token-expiry-${sandboxId}`}
                className="text-sm text-brand-main-200"
              >
                Expires in
              </Label>
              <div className="relative">
                <Input
                  id={`ssh-token-expiry-${sandboxId}`}
                  type="number"
                  min={1}
                  max={1440}
                  value={expiresInMinutes}
                  onChange={(e) =>
                    setExpiresInMinutes(clampTokenMinutes(Number(e.target.value)))
                  }
                  className="pr-11 font-mono"
                />
                <span className="pointer-events-none absolute right-3 top-1/2 -translate-y-1/2 text-sm text-brand-main-400">
                  min
                </span>
              </div>
            </div>
            <Button
              variant="outline"
              onClick={handleCreateToken}
              disabled={createToken.isPending || !canEdit}
              title={canEdit ? undefined : 'Your role can view SSH access but not create tokens.'}
            >
              {createToken.isPending ? 'Creating…' : 'Create token'}
            </Button>
          </div>
        ) : (
          <p className={QUIET}>
            {sshDisabledMessage(sshInfo.disabledReason, 'Temporary tokens are unavailable for this sandbox.')}
          </p>
        )}

        {createdCommand && (
          <div {...replayBlock} className="space-y-2 pt-1">
            <p className="flex gap-2 text-sm leading-6 text-info">
              <Iconify.Icon icon="lucide:info" className="mt-1 size-4 shrink-0" />
              Copy the token before closing this dialog. Paste it when your SSH app asks for a token.
            </p>
            <CopyField
              value={createdCommand}
              label="Copy temporary SSH command"
              onCopy={() => copyText(createdCommand, 'Temporary SSH command copied')}
            />
            {createdToken && (
              <CopyField
                prefix="Token"
                value={createdToken}
                label="Copy temporary SSH token"
                onCopy={() => copyText(createdToken, 'Temporary SSH token copied')}
              />
            )}
            {tokenHandoff && <ConnectFromPhone key={createdToken} handoff={tokenHandoff} />}
          </div>
        )}
      </section>

      <section className="space-y-2.5">
        <div className="flex items-baseline justify-between gap-3">
          <SectionHeading
            title="Active tokens"
            hint="Revoke a token once you're done with it."
          />
          {activeTokens.length > 0 && (
            <span className="shrink-0 text-sm text-brand-main-400">
              {activeTokens.length} active
            </span>
          )}
        </div>
        {tokensLoading ? (
          <p className={QUIET}>Loading tokens…</p>
        ) : activeTokens.length === 0 ? (
          <ListEmpty compact icon={KeyRound} title="No active tokens">
            Create a token to connect to this sandbox over SSH.
          </ListEmpty>
        ) : (
          <ul className="divide-y divide-[var(--es-edge)] rounded-lg border border-[var(--es-edge)]">
            {activeTokens.map((token) => (
              <li key={token.id} className="flex items-center gap-3 px-3 py-2">
                <div className="min-w-0 flex-1">
                  <div className="truncate font-mono text-[13px] text-brand-main-100">
                    {token.tokenPrefix}…
                  </div>
                  <div className="mt-0.5 text-sm text-brand-main-400">
                    Expires {formatTokenTime(token.expiresAt)}
                    {token.lastUsedAt
                      ? ` · used ${formatTokenTime(token.lastUsedAt)}`
                      : ''}
                  </div>
                </div>
                {canEdit && (
                  <Button
                    variant="ghost"
                    size="sm"
                    disabled={revokeToken.isPending}
                    className="text-danger"
                    onClick={() => setRevoking(token.id)}
                  >
                    Revoke
                  </Button>
                )}
              </li>
            ))}
          </ul>
        )}
      </section>
      <ConsoleConfirm
        open={!!revoking}
        title="Revoke this token?"
        description="It stops working right away, and its command can't be used to connect again."
        confirmLabel="Revoke token"
        pending={revokeToken.isPending}
        onCancel={() => setRevoking(undefined)}
        onConfirm={confirmRevoke}
      />
    </div>
  )
}

/**
 * A QR code a phone scans to connect. With a token it opens the handoff
 * page, which carries the token for pasting; without one it opens the same
 * page with just the address. Hidden until asked for, since the token code
 * lets anyone who scans it connect.
 */
function ConnectFromPhone({ handoff }: { handoff: SSHHandoff }) {
  const [open, setOpen] = useState(false)
  const target = sshQRTarget(window.location.origin, import.meta.env.BASE_URL ?? '/', handoff)
  if (target.kind === 'unavailable') return null

  if (!open) {
    return (
      <Button variant="outline" size="sm" onClick={() => setOpen(true)}>
        <Iconify.Icon icon="lucide:qr-code" className="size-3.5" />
        Connect from phone
      </Button>
    )
  }

  const withToken = !!handoff.token
  let caption: string
  if (target.kind === 'page') {
    caption = withToken
      ? 'Opens a page with this token, a button for your SSH app, and the details to add the sandbox by hand. Anyone who scans it can connect until the token expires.'
      : "Opens a page with this sandbox's address and a button for your SSH app. The app needs a key that's registered to your account."
  } else {
    caption = withToken
      ? "Opens your SSH app with this sandbox's address. Your phone can't reach this console, so type the token when the app asks for it."
      : "Opens your SSH app with this sandbox's address. The app needs a key that's registered to your account."
  }

  return (
    <div className="flex flex-col gap-3 rounded-lg border border-[var(--es-edge)] p-3 sm:flex-row sm:items-start">
      {/* Dark modules on white with a quiet zone, in both themes: phone
          cameras often fail to read inverted codes. Blocked from session
          replay: the code is drawn as SVG paths, which text masking doesn't
          cover, and a recording of it is the token. */}
      <div {...replayBlock} className="w-fit shrink-0 rounded-md bg-white p-1.5 text-black">
        <QRCodeSVG
          value={target.value}
          size={176}
          level="L"
          marginSize={2}
          bgColor="transparent"
          fgColor="currentColor"
          title={withToken ? 'QR code to connect with this token' : 'QR code to connect to this sandbox'}
        />
      </div>
      <div className="min-w-0 space-y-1.5">
        <p className="text-sm font-medium text-brand-main-50">Scan with your phone's camera</p>
        <p className="text-sm leading-6 text-brand-main-300">{caption}</p>
        <button type="button" className={SETTINGS_LINK} onClick={() => setOpen(false)}>
          Hide code
        </button>
      </div>
    </div>
  )
}

/** The quiet sentence a section shows in place of its controls. */
const QUIET = 'text-sm leading-6 text-brand-main-400'

function SectionHeading({ title, hint }: { title: string; hint: string }) {
  return (
    <div className="min-w-0">
      <h3 className="text-[15px] font-medium text-brand-main-50">{title}</h3>
      <p className="mt-0.5 text-sm leading-6 text-brand-main-300">{hint}</p>
    </div>
  )
}

/** A value to copy: wraps rather than scrolls, so the whole command shows. */
function CopyField({
  value,
  label,
  onCopy,
  copied,
  prefix,
}: {
  value: string
  label: string
  onCopy: () => void
  copied?: boolean
  prefix?: string
}) {
  return (
    <div className="flex items-start gap-2 rounded-lg border border-[var(--es-edge)] bg-brand-main-950/40 py-1.5 pl-3 pr-1.5">
      <code className="min-w-0 flex-1 break-all py-1 font-mono text-[13px] leading-6 text-brand-main-100">
        {prefix && <span className="mr-2 text-brand-main-400">{prefix}</span>}
        {prefix ? <span className="text-brand-main-50">{value}</span> : <SSHCommand command={value} />}
      </code>
      <Button
        variant="ghost"
        size="icon"
        aria-label={label}
        title={label}
        onClick={onCopy}
        className="size-7 shrink-0 text-brand-main-300 hover:text-brand-main-50"
      >
        <Iconify.Icon icon={copied ? 'lucide:check' : 'lucide:copy'} className="size-3.5" />
      </Button>
    </div>
  )
}

/**
 * The sentence for why SSH is off. The gateway's reasons are written for
 * operators; known ones get a plain sentence and anything else the fallback.
 */
export function sshDisabledMessage(reason: string | undefined, fallback: string): string {
  const normalized = reason?.toLowerCase() ?? ''
  if (normalized.includes('proxy is not configured')) return "SSH isn't available on this deployment."
  if (normalized.includes('not running')) return 'SSH unlocks when the sandbox is running.'
  if (normalized.includes('no ssh key')) return 'Add an SSH key to your account to connect with it.'
  if (normalized.includes('ssh access has not been granted')) return "Your SSH key doesn't have access to this sandbox yet. Use a temporary token instead."
  return fallback
}

function isKeyBasedOnlySSHBlock(reason?: string): boolean {
  const normalized = reason?.toLowerCase() ?? ''
  return (
    normalized.includes('no ssh key') ||
    normalized.includes('ssh access has not been granted')
  )
}

function isTokenExpired(expiresAt: string | undefined, now: number): boolean {
  if (!expiresAt) return false
  const expiresAtMs = Date.parse(expiresAt)
  return Number.isFinite(expiresAtMs) && expiresAtMs <= now
}

function clampTokenMinutes(value: number): number {
  if (!Number.isFinite(value)) return 60
  return Math.min(1440, Math.max(1, Math.round(value)))
}

function formatTokenTime(value?: string): string {
  return friendlyTime(value)
}

function simplifySSHCommand(value: string): string {
  return value
    .replace(/\s+-o\s+StrictHostKeyChecking=no/g, '')
    .replace(/\s+-o\s+UserKnownHostsFile=\/dev\/null/g, '')
    .trim()
}

function isValidSSHUser(value?: string): boolean {
  return !!value && /^[A-Za-z0-9._-]+$/.test(value)
}

function parseSSHCommand(
  value: string,
): { user: string; host: string; port?: string } | null {
  const match = value.match(/^ssh\s+([^\s@]+)@([^\s]+)(?:\s+-p\s+(\d+))?$/)
  if (!match) return null
  return { user: match[1], host: match[2], port: match[3] }
}

function formatSafeSSHCommand(sshInfo: {
  connectionString?: string
  shortCode?: string
  sandboxId?: string
  host?: string
  port?: number
}): string {
  const existing = simplifySSHCommand(sshInfo.connectionString ?? '')
  const parsed = parseSSHCommand(existing)
  if (parsed && isValidSSHUser(parsed.user)) return existing
  const user = isValidSSHUser(sshInfo.shortCode)
    ? sshInfo.shortCode
    : isValidSSHUser(sshInfo.sandboxId)
      ? sshInfo.sandboxId
      : undefined
  if (!user || !sshInfo.host) return existing
  return formatSSHCommand(user, sshInfo.host, sshInfo.port)
}

function formatSSHCommand(user: string, host: string, port?: number): string {
  return `ssh ${user}@${host}${port && port !== 22 ? ` -p ${port}` : ''}`
}

/**
 * An SSH command, coloured like a shell prompt would show it: the program,
 * the user, the host and any flags each in their own tone. Anything that
 * isn't `ssh user@host [flags]` is shown as plain text.
 */
function SSHCommand({ command }: { command: string }) {
  const match = command.match(/^(ssh)\s+([^\s@]+)@(\S+)(.*)$/)
  if (!match) return <>{command}</>
  const [, program, user, host, rest] = match
  return (
    <>
      <span className="text-brand-main-50">{program}</span>{' '}
      <span className="text-success">{user}</span>
      <span className="text-brand-main-400">@</span>
      <span className="text-info">{host}</span>
      {rest && <span className="text-warning">{rest}</span>}
    </>
  )
}
