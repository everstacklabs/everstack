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

// A release image is a gateway asset. Never send the browser to a customer
// host, or accept credentials or signed query strings as image sources.
export function gatewayImageAddress(value: unknown, baseUrl: string) {
  if (typeof value !== 'string' || !/^(?:https?:\/\/[^/@]+)?\/(?!\/).+/i.test(value)) return
  if (/[\\\s?#]/.test(value)) return
  try {
    const gateway = new URL(baseUrl)
    const image = new URL(value, gateway)
    if (image.protocol !== 'https:' && image.protocol !== 'http:') return
    if (image.origin === gateway.origin && !image.username && !image.password) return image.href
  } catch {
    return
  }
}
