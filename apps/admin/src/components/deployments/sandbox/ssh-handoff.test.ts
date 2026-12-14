// @vitest-environment jsdom
import { beforeEach, describe, expect, it } from 'vitest'
import { buildSSHHandoffURL, parseSSHCommandParts, sshQRTarget, sshURI } from './ssh-handoff'

type Parsed = {
  user: string
  host: string
  port: number
  token?: string
  name?: string
  expiresAt?: number
}
type Page = {
  parseHandoff: (hash: string) => Parsed | null
  sshURI: (p: Parsed) => string
  sshCommand: (p: Parsed) => string
  render: (doc: Document, data: Parsed | null, now?: number) => void
}

// The handoff page is plain JS served from public/; the builder here and
// the parser there must agree on the fragment.
// A plain-JS module without types, so it's imported through a variable.
const pagePath = '../../../../public/ssh-connect.js'
const page = (await import(/* @vite-ignore */ pagePath)) as Page

const TOKEN = 'ssht_abcdefghijklmnopqrstuvwxyz012345'

function fragmentOf(url: string): string {
  return new URL(url).hash
}

describe('SSH handoff URL', () => {
  it('round-trips through the page parser', () => {
    const url = buildSSHHandoffURL('https://acme.everstack.ai', '/', {
      user: 'soft-lynx',
      host: 'ssh.eu-gra-1.evs.run',
      port: 22,
      token: TOKEN,
      name: 'my sandbox',
      expiresAt: '2026-12-07T10:00:00Z',
    })
    expect(url.startsWith('https://acme.everstack.ai/ssh-connect.html#')).toBe(true)
    expect(page.parseHandoff(fragmentOf(url))).toEqual({
      user: 'soft-lynx',
      host: 'ssh.eu-gra-1.evs.run',
      port: 22,
      token: TOKEN,
      name: 'my sandbox',
      expiresAt: Date.parse('2026-12-07T10:00:00Z'),
    })
  })

  it('keeps the token out of the path and query', () => {
    const url = new URL(
      buildSSHHandoffURL('https://acme.everstack.ai', '/console/', { user: 'u', host: 'h.example', port: 2222, token: TOKEN }),
    )
    expect(url.pathname).toBe('/console/ssh-connect.html')
    expect(url.search).toBe('')
    expect(url.hash).toContain(TOKEN)
  })

  it('agrees with the page on the ssh:// link', () => {
    const parsed = page.parseHandoff(fragmentOf(buildSSHHandoffURL('https://x.dev', '/', { user: 'u', host: 'h.example', port: 2222 })))!
    expect(page.sshURI(parsed)).toBe(sshURI({ user: 'u', host: 'h.example', port: 2222 }))
    expect(page.sshURI(parsed)).toBe('ssh://u@h.example:2222')
    expect(page.sshCommand(parsed)).toBe('ssh u@h.example -p 2222')
  })
})

describe('handoff page parser', () => {
  const ok = 'v=1&u=soft-lynx&h=ssh.example.com&p=22'

  beforeEach(() => {
    document.body.innerHTML = `
      <main id="ssh-connect" data-state="loading">
        <h1 id="title"></h1><p id="expiry" hidden></p>
        <a id="open-app" href="#"></a>
        ${['token', 'user', 'host', 'port', 'command']
          .map((id) => `<div id="row-${id}" hidden><code data-value></code><button>Copy</button></div>`)
          .join('')}
      </main>`
  })

  it('rejects links without the core fields', () => {
    expect(page.parseHandoff('')).toBeNull()
    expect(page.parseHandoff('#u=a&h=b.example')).toBeNull()
    expect(page.parseHandoff('#v=1&h=b.example')).toBeNull()
  })

  it('rejects crafted values', () => {
    expect(page.parseHandoff(`#v=1&u=${encodeURIComponent('javascript:alert(1)')}&h=b.example`)).toBeNull()
    expect(page.parseHandoff(`#v=1&u=a&h=${encodeURIComponent('evil.example/path')}`)).toBeNull()
    expect(page.parseHandoff(`#v=1&u=a&h=${encodeURIComponent('<img src=x>')}`)).toBeNull()
    expect(page.parseHandoff('#v=1&u=a&h=b.example&p=0')).toBeNull()
    expect(page.parseHandoff('#v=1&u=a&h=b.example&p=70000')).toBeNull()
    expect(page.parseHandoff('#v=1&u=a&h=b.example&p=22abc')).toBeNull()
    expect(page.parseHandoff('#v=1&u=-oProxyCommand&h=b.example')).toBeNull()
  })

  it('shows a crafted link as incomplete, with nothing from it on the page', () => {
    const crafted = `#v=1&u=${encodeURIComponent('<img src=x onerror=alert(1)>')}&h=b.example&t=${TOKEN}`
    page.render(document, page.parseHandoff(crafted))
    expect(document.getElementById('ssh-connect')!.dataset.state).toBe('invalid')
    expect(document.body.innerHTML).not.toContain('onerror')
    expect(document.body.innerHTML).not.toContain(TOKEN)
    expect(document.getElementById('open-app')!.getAttribute('href')).toBe('#')
  })

  it('drops optional fields that fail validation', () => {
    const parsed = page.parseHandoff(
      `#${ok}&t=${encodeURIComponent('not-a-token')}&n=${encodeURIComponent('<script>')}&exp=soon`,
    )
    expect(parsed).toEqual({ user: 'soft-lynx', host: 'ssh.example.com', port: 22 })
  })

  it('renders a valid link with the token to copy and an ssh:// button', () => {
    const parsed = page.parseHandoff(`#${ok}&t=${TOKEN}&exp=${Date.now() + 600_000}`)
    page.render(document, parsed)
    expect(document.getElementById('ssh-connect')!.dataset.state).toBe('token')
    expect(document.querySelector('#row-token code')!.textContent).toBe(TOKEN)
    expect(document.getElementById('open-app')!.getAttribute('href')).toBe('ssh://soft-lynx@ssh.example.com')
    expect(document.querySelector('#row-command code')!.textContent).toBe('ssh soft-lynx@ssh.example.com')
  })

  it('hides an expired token', () => {
    const parsed = page.parseHandoff(`#${ok}&t=${TOKEN}&exp=${Date.now() - 1000}`)
    page.render(document, parsed)
    expect(document.getElementById('ssh-connect')!.dataset.state).toBe('expired')
    expect(document.getElementById('row-token')!.hidden).toBe(true)
  })
})

describe('sshQRTarget', () => {
  const handoff = { user: 'soft-lynx', host: 'ssh.eu-gra-1.evs.run', port: 22, token: TOKEN }

  it('links the handoff page when the console is reachable', () => {
    const target = sshQRTarget('https://acme.everstack.ai', '/', handoff)
    expect(target.kind).toBe('page')
  })

  it('falls back to the bare address on a localhost console', () => {
    expect(sshQRTarget('http://localhost:3000', '/', handoff)).toEqual({ kind: 'ssh-uri', value: 'ssh://soft-lynx@ssh.eu-gra-1.evs.run' })
  })

  it('offers nothing when SSH itself is on localhost', () => {
    expect(sshQRTarget('https://acme.everstack.ai', '/', { ...handoff, host: '127.0.0.1', port: 2223 })).toEqual({ kind: 'unavailable' })
  })
})

describe('parseSSHCommandParts', () => {
  it('reads the gateway formats', () => {
    expect(parseSSHCommandParts('ssh soft-lynx@ssh.example')).toEqual({ user: 'soft-lynx', host: 'ssh.example', port: 22 })
    expect(parseSSHCommandParts('ssh a@b.example -p 2223')).toEqual({ user: 'a', host: 'b.example', port: 2223 })
    expect(parseSSHCommandParts('scp a@b')).toBeNull()
  })
})
