// Phone handoff page for sandbox SSH. The sandbox's SSH panel shows a QR
// code that opens this page with the connection details in the URL
// fragment. The fragment never reaches the server, and this page sends
// nothing anywhere: it validates what it was given, shows it with copy
// buttons, and strips the fragment from the address bar and history.
//
// The fragment is attacker-controllable (anyone can craft a link to this
// origin), so every value is checked against a strict pattern and only
// ever written with textContent. Keep it that way: no innerHTML, no
// values in href except the ssh:// link built from validated parts.
//
// Anyone can also point this page at a host of their choosing, so it
// never vouches for the host: no host key fingerprint, nothing that tells
// the reader the address has been checked.

const USER_RE = /^[A-Za-z0-9._][A-Za-z0-9._-]{0,127}$/
const HOSTNAME_RE =
  /^(?=.{1,253}$)[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$/
const IPV6_RE = /^\[[0-9A-Fa-f:.]{2,45}\]$/
const TOKEN_RE = /^ssht_[A-Za-z0-9_-]{16,128}$/
const NAME_RE = /^[A-Za-z0-9._ -]{1,64}$/

/**
 * Parse and validate a handoff fragment. Returns null unless user, host
 * and port are all valid. Optional fields that fail validation are
 * dropped rather than shown.
 */
export function parseHandoff(hash) {
  const params = new URLSearchParams(String(hash || '').replace(/^#/, ''))
  if (params.get('v') !== '1') return null

  const user = params.get('u') || ''
  const host = params.get('h') || ''
  const portRaw = params.get('p') || '22'
  if (!USER_RE.test(user)) return null
  if (!HOSTNAME_RE.test(host) && !IPV6_RE.test(host)) return null
  if (!/^\d{1,5}$/.test(portRaw)) return null
  const port = Number(portRaw)
  if (port < 1 || port > 65535) return null

  const out = { user, host, port }
  const token = params.get('t') || ''
  if (TOKEN_RE.test(token)) out.token = token
  const name = params.get('n') || ''
  if (NAME_RE.test(name)) out.name = name
  const exp = params.get('exp') || ''
  if (/^\d{10,13}$/.test(exp)) out.expiresAt = Number(exp)
  return out
}

/** ssh://user@host[:port], the link phone SSH apps register for. */
export function sshURI({ user, host, port }) {
  return `ssh://${user}@${host}${port === 22 ? '' : `:${port}`}`
}

/** The same connection as a terminal command. */
export function sshCommand({ user, host, port }) {
  const bareHost = host.replace(/^\[(.*)\]$/, '$1')
  return `ssh ${user}@${bareHost}${port === 22 ? '' : ` -p ${port}`}`
}

function copy(value, button) {
  const done = () => {
    const label = button.textContent
    button.textContent = 'Copied'
    button.dataset.copied = 'true'
    setTimeout(() => {
      button.textContent = label
      delete button.dataset.copied
    }, 1600)
  }
  if (navigator.clipboard && window.isSecureContext) {
    navigator.clipboard.writeText(value).then(done, () => fallbackCopy(value, done))
  } else {
    fallbackCopy(value, done)
  }
}

function fallbackCopy(value, done) {
  const field = document.createElement('textarea')
  field.value = value
  field.setAttribute('readonly', '')
  field.style.position = 'fixed'
  field.style.opacity = '0'
  document.body.appendChild(field)
  field.select()
  try {
    if (document.execCommand('copy')) done()
  } finally {
    field.remove()
  }
}

function formatExpiry(ms, now) {
  const minutes = Math.round((ms - now) / 60000)
  const at = new Date(ms).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' })
  if (minutes <= 0) return `Expired at ${at}`
  if (minutes < 60) return `Expires at ${at}, in ${minutes} min`
  const hours = Math.round(minutes / 60)
  return `Expires at ${at}, in about ${hours} ${hours === 1 ? 'hour' : 'hours'}`
}

function field(doc, id, value) {
  const row = doc.getElementById(id)
  if (!row) return
  if (!value) {
    row.hidden = true
    return
  }
  row.hidden = false
  const valueEl = row.querySelector('[data-value]')
  if (valueEl) valueEl.textContent = value
  const button = row.querySelector('button')
  if (button) button.addEventListener('click', () => copy(value, button))
}

export function render(doc, data, now = Date.now()) {
  const root = doc.getElementById('ssh-connect')
  if (!root) return
  if (!data) {
    root.dataset.state = 'invalid'
    return
  }
  const expired = data.token && data.expiresAt && data.expiresAt <= now
  root.dataset.state = expired ? 'expired' : data.token ? 'token' : 'key'

  doc.getElementById('title').textContent = data.name ? `Connect to ${data.name}` : 'Connect to your sandbox'
  doc.title = data.name ? `SSH to ${data.name}` : 'SSH to sandbox'

  const open = doc.getElementById('open-app')
  open.href = sshURI(data)

  const expiry = doc.getElementById('expiry')
  if (data.expiresAt) {
    expiry.hidden = false
    expiry.textContent = formatExpiry(data.expiresAt, now)
  }

  field(doc, 'row-token', expired ? '' : data.token)
  field(doc, 'row-user', data.user)
  field(doc, 'row-host', data.host.replace(/^\[(.*)\]$/, '$1'))
  field(doc, 'row-port', String(data.port))
  field(doc, 'row-command', sshCommand(data))
}

if (typeof document !== 'undefined' && document.getElementById('ssh-connect')) {
  const data = parseHandoff(window.location.hash)
  // Drop the fragment so the token doesn't sit in the address bar or the
  // browser's history entry for this page.
  if (window.location.hash) {
    window.history.replaceState(null, '', window.location.pathname + window.location.search)
  }
  render(document, data)
}
