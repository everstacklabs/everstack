// The gateway issues origin-only app addresses. Reject credentials, signed
// links and paths, including those a URL parser would silently normalize.
export function publicAddress(value: unknown) {
  if (typeof value !== 'string' || !/^https:\/\/[a-z0-9.-]+(?::\d+)?\/?$/i.test(value)) return
  try {
    const url = new URL(value)
    if (url.protocol === 'https:' && url.hostname) return { href: url.href, host: url.host }
  } catch {
    return
  }
}
