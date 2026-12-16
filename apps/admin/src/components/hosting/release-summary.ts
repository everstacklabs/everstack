import {
  canRedeploy, commitTitle, isCurrent, kindLabel, refWords, releaseKind, repoName,
} from '@/components/deployments/sandbox/deployments/release-model'
import type { AppStatus } from '@/server/sandbox-app'

// Excerpts are untrusted single lines. Omit commands, credentials, signed
// links and assignments wholesale, before trimming the display length.
export function excerpt(value: unknown) {
  if (typeof value !== 'string') return
  const text = value.split(/[\r\n]/, 1)[0].trim()
  if (!text || /[\u0000-\u001f\u007f\u202a-\u202e\u2066-\u2069]/.test(text)) return
  if (/:\/\/|=|^\$ |BEGIN .*KEY|["'][\w.-]+["']\s*:|\b[A-Z]+(?:_[A-Z0-9]+)+\s*:/.test(text)) return
  if (/(?:^|[^a-z0-9])(?:basic|bearer|authorization|cookie|password|token|secret|api[-_ ]?key)(?:$|[^a-z0-9])/i.test(text)) return
  if (/(?:sk-|gh[pousr]_|github_pat_|AKIA|eyJ)[\w.-]{6,}|[\w+/-]{32,}/.test(text)) return
  return text.slice(0, 160)
}

export function releaseSummary(app: AppStatus) {
  const latest = app.history?.[0]
  if (!latest) return
  const current = app.history?.find((item) => isCurrent(item, app))
  const repo = repoName(latest.repo)
  return {
    title: excerpt(commitTitle(latest)),
    ref: excerpt(refWords(latest)),
    repo: /^[\w.-]+\/[\w.-]+$/.test(repo) ? excerpt(repo) : undefined,
    author: excerpt(latest.commit_author),
    when: Number.isFinite(Date.parse(latest.created_at)) ? latest.created_at : undefined,
    source: kindLabel(releaseKind(latest)),
    linkable: !!current && canRedeploy(current),
  }
}

export function customDomain(value: unknown) {
  if (typeof value !== 'string' || value.length > 253) return
  const labels = value.split('.')
  if (labels.length < 2 || labels.some((label) => !/^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/i.test(label))) return
  return value.toLowerCase()
}
