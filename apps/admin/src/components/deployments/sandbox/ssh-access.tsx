/**
 * SSH access to one sandbox: the command to connect with, and short-lived
 * tokens for it. Shown under Settings on the sandbox's page.
 */
import { useEffect, useState } from 'react'
import {
  useCreateSandboxSSHToken,
  useRevokeSandboxSSHToken,
  useSandboxSSHInfo,
  useSandboxSSHTokens,
} from '@/hooks/deployments/use-sandbox-ssh'
import { toast } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { ui } from '@everstack/ui'
import { isSandboxRunning } from './lifecycle'
import { useSandboxContext } from './sandbox-context'

const { Button, Input, Label } = ui

/** The Settings section: SSH access for the sandbox this page is about. */
export function SSHAccessSection() {
  const { activeSandboxId, instances } = useSandboxContext()
  const instance = instances.find((item) => item.id === activeSandboxId)
  if (!instance) return null
  return (
    <div className="max-w-3xl p-4">
      <SSHAccessPanel sandboxId={instance.id} enabled={isSandboxRunning(instance)} />
    </div>
  )
}

export function SSHAccessPanel({
  sandboxId,
  enabled,
}: {
  sandboxId: string
  enabled: boolean
}) {
  const { data: sshInfo, isLoading } = useSandboxSSHInfo(
    enabled ? sandboxId : undefined,
  )
  const { data: tokenData, isLoading: tokensLoading } = useSandboxSSHTokens(
    enabled ? sandboxId : undefined,
  )
  const createToken = useCreateSandboxSSHToken()
  const revokeToken = useRevokeSandboxSSHToken()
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
      .filter((expiresAt) => Number.isFinite(expiresAt) && expiresAt > now)
      .sort((a, b) => a - b)[0]
    if (!nextExpiry) return

    const timeout = window.setTimeout(
      () => setNow(Date.now()),
      Math.max(0, nextExpiry - now + 1000),
    )
    return () => window.clearTimeout(timeout)
  }, [tokenData?.tokens, now])

  useEffect(() => {
    if (!createdTokenId) return
    const listedToken = tokenData?.tokens?.find(
      (token) => token.id === createdTokenId,
    )
    const createdTokenInactive =
      isTokenExpired(createdTokenExpiresAt, now) ||
      (listedToken
        ? !!listedToken.revokedAt || isTokenExpired(listedToken.expiresAt, now)
        : !!tokenData?.tokens)
    if (!createdTokenInactive) return
    setCreatedCommand('')
    setCreatedToken('')
    setCreatedTokenId('')
    setCreatedTokenExpiresAt('')
  }, [createdTokenExpiresAt, createdTokenId, now, tokenData?.tokens])

  if (!enabled) {
    return (
      <section className="rounded-md border border-brand-main-800/70 bg-brand-main-900/30 px-3 py-2.5">
        <div className="flex items-center gap-2 text-sm text-white/55 light:text-black/55">
          <Iconify.Icon
            icon="heroicons:key"
            className="size-4 text-white/30 light:text-black/30"
          />
          <span>SSH unlocks when the sandbox is running.</span>
        </div>
      </section>
    )
  }

  if (isLoading) {
    return (
      <section className="rounded-md border border-brand-main-800/70 bg-brand-main-900/30 px-3 py-2.5 text-sm text-white/40 light:text-black/40">
        Loading SSH access...
      </section>
    )
  }

  if (!sshInfo) {
    return (
      <section className="rounded-md border border-brand-main-800/70 bg-brand-main-900/30 px-3 py-2.5">
        <p className="text-sm text-white/45 light:text-black/45">
          SSH is unavailable for this sandbox.
        </p>
      </section>
    )
  }

  const keyBasedEnabled = sshInfo.enabled
  const temporaryTokensEnabled =
    sshInfo.enabled || isKeyBasedOnlySSHBlock(sshInfo.disabledReason)
  const connStr = keyBasedEnabled ? formatSafeSSHCommand(sshInfo) : ''
  const parsed = parseSSHCommand(connStr)
  const user = parsed?.user ?? ''
  const host = parsed?.host ?? sshInfo.host ?? ''
  const shortLabel = user && host ? `${user}@${host}` : connStr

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
          copyText(data.connectionString, 'Temporary SSH command copied')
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

  return (
    // min-w-0: inside a dialog this is a grid item, which otherwise grows to
    // fit the longest command and pushes every card past the dialog's edge.
    <div className="min-w-0 space-y-3">
      <section className="rounded-md border border-brand-main-800/70 bg-brand-main-900/30 p-3">
        <div className="mb-3 flex items-start justify-between gap-3">
          <div>
            <Label className="text-sm text-white light:text-brand-main-50">
              Key-based SSH
            </Label>
            <p className="mt-1 text-xs text-white/45 light:text-black/45">
              Uses your registered SSH keys for this sandbox.
            </p>
          </div>
          {keyBasedEnabled && (
            <button
              type="button"
              onClick={() => copyText(connStr, 'SSH command copied')}
              className="inline-flex shrink-0 items-center gap-1.5 rounded-md border border-brand-main-600 bg-brand-main-800 px-2.5 py-1.5 text-xs text-white/65 light:text-black/65 transition-colors hover:border-brand-secondary-500/40 hover:text-white light:hover:text-brand-main-50"
            >
              <Iconify.Icon
                icon={
                  copied ? 'heroicons:check' : 'heroicons:clipboard-document'
                }
                className="size-3.5"
              />
              Copy
            </button>
          )}
        </div>
        {keyBasedEnabled ? (
          <code className="block break-all rounded-md border border-brand-main-700 bg-black/35 px-3 py-2.5 font-mono text-xs text-brand-secondary-200 scrollbar-macos">
            {connStr}
          </code>
        ) : (
          <div className="rounded-md border border-dashed border-brand-main-700 bg-black/15 px-3 py-2.5 text-xs text-white/40 light:text-black/40">
            {sshInfo.disabledReason ||
              'Add an SSH key to use persistent key-based SSH.'}
          </div>
        )}
        {keyBasedEnabled && shortLabel && (
          <div className="mt-3 flex items-center gap-2 text-[11px] text-white/35 light:text-black/35">
            <Iconify.Icon
              icon="heroicons:identification"
              className="size-3.5"
            />
            <span className="font-mono">{shortLabel}</span>
          </div>
        )}
      </section>

      <section className="rounded-md border border-brand-main-800/70 bg-brand-main-900/30 p-3">
        <div className="mb-3">
          <Label className="text-sm text-white light:text-brand-main-50">
            Temporary token
          </Label>
          <p className="mt-1 text-xs text-white/45 light:text-black/45">
            Generate a one-time command for short-lived debugging access. No
            registered SSH key required.
          </p>
        </div>
        <div className="flex items-end gap-3">
          <div className="min-w-0 flex-1 space-y-1.5">
            <Label
              htmlFor={`ssh-token-expiry-${sandboxId}`}
              className="text-xs text-white/55 light:text-black/55"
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
                className="h-9 pr-12 font-mono"
              />
              <span className="pointer-events-none absolute right-3 top-1/2 -translate-y-1/2 text-xs text-white/35 light:text-black/35">
                min
              </span>
            </div>
          </div>
          <Button
            onClick={handleCreateToken}
            disabled={!temporaryTokensEnabled || createToken.isPending}
            className="h-9 shrink-0"
          >
            {createToken.isPending ? 'Creating...' : 'Create'}
          </Button>
        </div>
        {!temporaryTokensEnabled && (
          <div className="mt-3 rounded-md border border-dashed border-brand-main-700 bg-black/15 px-3 py-2 text-xs text-white/40 light:text-black/40">
            {sshInfo.disabledReason ||
              'Temporary SSH tokens are unavailable for this sandbox.'}
          </div>
        )}

        {createdCommand && (
          <div className="mt-4 rounded-lg border border-brand-secondary-500/25 bg-brand-secondary-600/10 p-3">
            <div className="mb-2 flex items-start gap-2 text-xs text-brand-secondary-100/80">
              <Iconify.Icon
                icon="heroicons:exclamation-circle"
                className="mt-0.5 size-4 shrink-0 text-brand-secondary-300"
              />
              Run the command, then paste the token when SSH prompts for it. The
              token cannot be viewed again.
            </div>
            <button
              type="button"
              onClick={() =>
                copyText(createdCommand, 'Temporary SSH command copied')
              }
              className="group flex w-full items-center gap-2 rounded-md border border-brand-secondary-500/20 bg-brand-main-950/35 px-3 py-2 text-left font-mono text-xs text-brand-secondary-50/90 transition-colors hover:border-brand-secondary-300/40"
            >
              <span className="min-w-0 flex-1 break-all">
                {createdCommand}
              </span>
              <Iconify.Icon
                icon="heroicons:clipboard-document"
                className="size-4 shrink-0 text-brand-secondary-200/60 group-hover:text-brand-secondary-100"
              />
            </button>
            {createdToken && (
              <button
                type="button"
                onClick={() =>
                  copyText(createdToken, 'Temporary SSH token copied')
                }
                className="group mt-2 flex w-full items-center gap-2 rounded-md border border-brand-secondary-500/20 bg-brand-main-950/35 px-3 py-2 text-left font-mono text-xs text-brand-secondary-50/90 transition-colors hover:border-brand-secondary-300/40"
              >
                <span className="text-brand-secondary-200/55">Token</span>
                <span className="min-w-0 flex-1 break-all">
                  {createdToken}
                </span>
                <Iconify.Icon
                  icon="heroicons:clipboard-document"
                  className="size-4 shrink-0 text-brand-secondary-200/60 group-hover:text-brand-secondary-100"
                />
              </button>
            )}
          </div>
        )}
      </section>

      <section className="rounded-md border border-brand-main-800/70 bg-brand-main-900/30 p-3">
        <div className="mb-3 flex items-start justify-between gap-3">
          <div>
            <Label className="text-sm text-white light:text-brand-main-50">
              Active tokens
            </Label>
            <p className="mt-1 text-xs text-white/45 light:text-black/45">
              Revoke tokens when a handoff is complete.
            </p>
          </div>
          <span className="text-xs text-white/30 light:text-black/30">
            {activeTokens.length} active
          </span>
        </div>
        <div className="max-h-52 space-y-2 overflow-auto pr-1 scrollbar-macos">
          {tokensLoading ? (
            <div className="rounded-md border border-brand-main-700 bg-brand-main-900/40 px-3 py-3 text-xs text-white/35 light:text-black/35">
              Loading tokens...
            </div>
          ) : activeTokens.length === 0 ? (
            <div className="rounded-md border border-dashed border-brand-main-700 bg-black/15 px-3 py-4 text-center text-xs text-white/35 light:text-black/35">
              No temporary SSH tokens are active.
            </div>
          ) : (
            activeTokens.map((token) => (
              <div
                key={token.id}
                className="flex items-center gap-3 rounded-md border border-brand-main-700 bg-black/20 px-3 py-2"
              >
                <div className="min-w-0 flex-1">
                  <div className="font-mono text-xs text-white/70 light:text-black/70">
                    {token.tokenPrefix}...
                  </div>
                  <div className="mt-0.5 text-[11px] text-white/30 light:text-black/30">
                    Expires {formatTokenTime(token.expiresAt)}
                    {token.lastUsedAt
                      ? ` · used ${formatTokenTime(token.lastUsedAt)}`
                      : ''}
                  </div>
                </div>
                <button
                  type="button"
                  disabled={revokeToken.isPending}
                  onClick={() =>
                    revokeToken.mutate(
                      { sandboxId, tokenId: token.id },
                      {
                        onSuccess: () => {
                          if (createdTokenId === token.id) {
                            setCreatedCommand('')
                            setCreatedToken('')
                            setCreatedTokenId('')
                            setCreatedTokenExpiresAt('')
                          }
                          toast.success('SSH token revoked')
                        },
                        onError: (err) =>
                          toast.error(`Failed to revoke token: ${err.message}`),
                      },
                    )
                  }
                  className="rounded border border-danger-border px-2 py-1 text-xs text-danger hover:bg-danger-surface disabled:opacity-50"
                >
                  Revoke
                </button>
              </div>
            ))
          )}
        </div>
      </section>
    </div>
  )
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
  if (!value) return 'unknown'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return 'unknown'
  return date.toLocaleString()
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
