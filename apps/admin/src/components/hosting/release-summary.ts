import {
  canRedeploy, commitTitle, isCurrent, kindLabel, refWords, releaseKind, repoName,
} from '@/components/deployments/sandbox/deployments/release-model'
import { timeAgo } from '@/components/deployments/sandbox/sandbox-model'
import type { AppStatus, Release } from '@/server/sandbox-app'

export function releaseAge(created?: string) {
  const words = timeAgo(created)
  if (words === '1 day ago') return 'Yesterday'
  return words.replace(/ hours? /, 'h ').replace(/ minutes? /, 'm ')
}

const providerKey = /\b(?:sk-[\w-]{6,}|gh[pousr]_[a-zA-Z0-9]{20,}|github_pat_\w{20,}|AKIA[A-Z0-9]{16})/g
const jwt = /\beyJ[\w-]+\.[\w-]+\.[\w-]+/g
const privateKey = /-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY(?: BLOCK)?-----(?:[\s\S]*?-----END (?:[A-Z0-9]+ )*PRIVATE KEY(?: BLOCK)?-----)?/g
const urlPassword = /(:\/\/(?:[^\s:/?#@]*:)?)[^\s/?#]+@/g
const authorization = /(\bauthorization["']?\s*:\s*["']?(?:bearer|basic)\s+)[\w.~+/-]+=*/gi
const field = /\b(?:(?:(?:access|refresh|id)[_-]?)?token|(?:client[_-]?)?secret|(?:db[_-]?)?password|api[_-]?key|x-amz-signature|sig)/
const assignment = new RegExp(
  String.raw`(${field.source}(?:\s*=|["']\s*:)\s*)("(?:\\.|[^"\\])*"|'[^']*'|[^\s&#"'<>;,)}[\]]+)`, 'gi',
)

function maskAssignment(match: string, prefix: string, value: string) {
  if (/^["']?\[redacted\]["']?$/i.test(value)) return match
  const quote = /^["']/.test(value) ? value[0] : ''
  return prefix + quote + '[redacted]' + quote
}

// Log history is already scrubbed by the recorder. Mask recognizable values
// before clipping so a credential crossing the display limit cannot leak.
export function excerpt(value: unknown, limit = 160) {
  if (typeof value !== 'string') return
  const text = value.split(/[\r\n\u2028\u2029]/, 1)[0].trim()
  if (!text || /[\u0000-\u001f\u007f-\u009f\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]/.test(text)) return
  return maskCredentials(text).slice(0, limit)
}

export function maskCredentials(text: string) {
  return text
    .replace(privateKey, '[redacted]')
    .replace(urlPassword, '$1[redacted]@')
    .replace(authorization, '$1[redacted]')
    .replace(assignment, maskAssignment)
    .replace(providerKey, '[redacted]')
    .replace(jwt, '[redacted]')
}

export function releaseSource(latest: Release) {
  const repo = latest.repo?.trim()
  const ref = latest.ref?.trim()
  const validRef = !ref || (/^[a-z0-9][\w.-]*(?:\/[\w.-]+)*$/i.test(ref) && !ref.includes('..'))
  const validRepo = repo && /^(?:https:\/\/github\.com\/)?[a-zA-Z0-9][\w.-]*\/[a-zA-Z0-9][\w.-]*$/.test(repo)
  return {
    ref: validRef ? excerpt(refWords(latest)) : undefined,
    repo: validRepo ? excerpt(repoName(repo)) : undefined,
  }
}

export function releaseSummary(app: AppStatus) {
  const latest = app.history?.[0]
  if (!latest) return
  const current = app.history?.find((item) => isCurrent(item, app))
  return {
    ...releaseSource(latest),
    title: excerpt(commitTitle(latest)),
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
