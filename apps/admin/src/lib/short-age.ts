/** How long ago, as a list's trailing meta: "now", "5m", "3h", "2d", then the date. */
export function shortAge(seconds: bigint | number | undefined): string {
  if (!seconds) return ''
  const ms = Number(seconds) * 1000
  const mins = Math.floor((Date.now() - ms) / 60_000)
  if (mins < 1) return 'now'
  if (mins < 60) return `${mins}m`
  const hours = Math.floor(mins / 60)
  if (hours < 24) return `${hours}h`
  const days = Math.floor(hours / 24)
  if (days < 7) return `${days}d`
  return new Date(ms).toLocaleDateString(undefined, {
    month: 'short',
    day: 'numeric',
  })
}
