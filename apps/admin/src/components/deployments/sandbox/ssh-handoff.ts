/**
 * Scan-to-connect for sandbox SSH. The QR code in the SSH panel opens
 * `public/ssh-connect.html` on this console's origin, with the connection
 * details in the URL fragment so they never reach a server or its logs.
 * That page validates and parses the fragment (`parseHandoff` in
 * `public/ssh-connect.js`); this module builds it.
 */

export const SSH_HANDOFF_PAGE = 'ssh-connect.html'

export interface SSHHandoff {
  user: string
  host: string
  port: number
  /** A temporary `ssht_` token. Absent for key-based SSH. */
  token?: string
  /** Sandbox name, shown as the page title. */
  name?: string
  /** Token expiry as an ISO timestamp. */
  expiresAt?: string
}

/** What the QR code should carry, or why there isn't one. */
export type SSHQRTarget =
  | { kind: 'page'; value: string }
  | { kind: 'ssh-uri'; value: string }
  | { kind: 'unavailable' }

const USER_RE = /^[A-Za-z0-9._][A-Za-z0-9._-]{0,127}$/

/**
 * Pick what a phone should scan. The handoff page needs the console to be
 * reachable from the phone; when it's on localhost the code carries just
 * the ssh:// address, and when SSH itself is on localhost a phone can't
 * connect at all.
 */
export function sshQRTarget(origin: string, basePath: string, handoff: SSHHandoff): SSHQRTarget {
  if (!USER_RE.test(handoff.user) || !handoff.host || isLoopbackHost(handoff.host)) {
    return { kind: 'unavailable' }
  }
  let originHost = ''
  try {
    originHost = new URL(origin).hostname
  } catch {
    // Unparseable origin: fall back to the bare address below.
  }
  if (!originHost || isLoopbackHost(originHost)) {
    return { kind: 'ssh-uri', value: sshURI(handoff) }
  }
  return { kind: 'page', value: buildSSHHandoffURL(origin, basePath, handoff) }
}

export function buildSSHHandoffURL(origin: string, basePath: string, handoff: SSHHandoff): string {
  const base = basePath.endsWith('/') ? basePath : `${basePath}/`
  const url = new URL(`${base}${SSH_HANDOFF_PAGE}`, origin)
  const params = new URLSearchParams({ v: '1', u: handoff.user, h: bracketIPv6(handoff.host), p: String(handoff.port || 22) })
  if (handoff.token) params.set('t', handoff.token)
  if (handoff.name) params.set('n', handoff.name)
  const exp = handoff.expiresAt ? Date.parse(handoff.expiresAt) : NaN
  if (Number.isFinite(exp)) params.set('exp', String(exp))
  url.hash = params.toString()
  return url.toString()
}

export function sshURI({ user, host, port }: Pick<SSHHandoff, 'user' | 'host' | 'port'>): string {
  const p = port || 22
  return `ssh://${user}@${bracketIPv6(host)}${p === 22 ? '' : `:${p}`}`
}

/** `ssh user@host [-p port]` as the gateway formats it, split into parts. */
export function parseSSHCommandParts(command: string): { user: string; host: string; port: number } | null {
  const match = command.trim().match(/^ssh\s+([^\s@]+)@(\S+?)(?:\s+-p\s+(\d+))?$/)
  if (!match) return null
  return { user: match[1], host: match[2], port: match[3] ? Number(match[3]) : 22 }
}

function bracketIPv6(host: string): string {
  return host.includes(':') && !host.startsWith('[') ? `[${host}]` : host
}

function isLoopbackHost(host: string): boolean {
  const h = host.toLowerCase().replace(/^\[(.*)\]$/, '$1')
  return h === 'localhost' || h.endsWith('.localhost') || h === '::1' || h.startsWith('127.') || h === '0.0.0.0'
}
