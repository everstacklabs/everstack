/**
 * Pure helpers for the GitHub panel on an issue: which state the panel is in
 * and what it offers, how a link reads, and the remembered repository. Kept
 * free of React so they can be tested.
 */
import {
  GitHubIssueAccess,
  GitHubLinkKind,
  GitHubLinkState,
  type GetGitHubIssueAccessResponse,
  type GitHubIssueInstallation,
  type GitHubLink,
} from '@everstack/proto/everstack/issues/v1/issues_pb'

/** What the panel shows. */
export type GitHubPanelState =
  | { kind: 'not-installed' }
  | { kind: 'app-lacks-permission'; installation: GitHubIssueInstallation }
  | { kind: 'not-approved'; installation: GitHubIssueInstallation }
  | { kind: 'unavailable'; installation?: GitHubIssueInstallation }
  | { kind: 'ready'; installations: GitHubIssueInstallation[] }

/**
 * The panel's state from the access check: ready with every ready
 * installation when any is; otherwise the first installation's problem, so
 * the action shown is the one that fixes it.
 */
export function githubPanelState(access: Pick<GetGitHubIssueAccessResponse, 'access' | 'installations'>): GitHubPanelState {
  const ready = access.installations.filter((i) => i.access === GitHubIssueAccess.GITHUB_ISSUE_ACCESS_READY)
  if (ready.length > 0) return { kind: 'ready', installations: ready }
  const first = access.installations[0]
  if (!first || access.access === GitHubIssueAccess.GITHUB_ISSUE_ACCESS_NOT_INSTALLED) return { kind: 'not-installed' }
  switch (first.access) {
    case GitHubIssueAccess.GITHUB_ISSUE_ACCESS_APP_LACKS_PERMISSION:
      return { kind: 'app-lacks-permission', installation: first }
    case GitHubIssueAccess.GITHUB_ISSUE_ACCESS_INSTALLATION_NOT_APPROVED:
      return { kind: 'not-approved', installation: first }
    default:
      return { kind: 'unavailable', installation: first }
  }
}

/**
 * A fix link is only followed when it is a github.com page: the server
 * builds it, but the console opens it in a new tab.
 */
export function safeGitHubURL(url: string | undefined): string | undefined {
  if (!url) return undefined
  try {
    const u = new URL(url)
    return u.protocol === 'https:' && u.hostname === 'github.com' ? u.toString() : undefined
  } catch {
    return undefined
  }
}

const ITEM_URL = /^https:\/\/github\.com\/([^/]+)\/([^/]+)\/(issues|pull)\/(\d+)$/

/** "owner/repo#12" for a GitHub issue or pull request URL, or the URL itself. */
export function githubRef(url: string): string {
  const m = ITEM_URL.exec(url)
  return m ? `${m[1]}/${m[2]}#${m[4]}` : url
}

/** The repository and number of a GitHub item URL, for layouts that keep the number visible. */
export function githubRefParts(url: string): { repository: string; number: string } | null {
  const m = ITEM_URL.exec(url)
  return m ? { repository: `${m[1]}/${m[2]}`, number: m[4]! } : null
}

/** Whether a URL names a pull request. */
export function isPullRequestURL(url: string): boolean {
  return ITEM_URL.exec(url)?.[3] === 'pull'
}

export type LinkStateMeta = { label: string; dot: string; text: string }

const LINK_STATE: Record<number, LinkStateMeta> = {
  [GitHubLinkState.GITHUB_LINK_STATE_OPEN]: { label: 'Open', dot: 'bg-success-solid', text: 'text-success' },
  [GitHubLinkState.GITHUB_LINK_STATE_CLOSED]: { label: 'Closed', dot: 'bg-white/35 light:bg-black/35', text: 'text-white/50 light:text-black/50' },
  [GitHubLinkState.GITHUB_LINK_STATE_MERGED]: { label: 'Merged', dot: 'bg-brand-secondary-400', text: 'text-brand-secondary-300 light:text-brand-secondary-700' },
}

export function linkStateMeta(state: GitHubLinkState): LinkStateMeta {
  return LINK_STATE[state] ?? LINK_STATE[GitHubLinkState.GITHUB_LINK_STATE_OPEN]!
}

/** The icon for a link: issue or pull request, by state. */
export function linkIcon(link: Pick<GitHubLink, 'kind' | 'state'>): string {
  if (link.kind === GitHubLinkKind.GITHUB_LINK_KIND_PULL_REQUEST) {
    return link.state === GitHubLinkState.GITHUB_LINK_STATE_MERGED ? 'lucide:git-merge' : 'lucide:git-pull-request'
  }
  return link.state === GitHubLinkState.GITHUB_LINK_STATE_CLOSED ? 'lucide:circle-check' : 'lucide:circle-dot'
}

/** What a row's GitHub mark says on hover. */
export function linkSummary(link: Pick<GitHubLink, 'url' | 'kind' | 'state'>): string {
  const what = link.kind === GitHubLinkKind.GITHUB_LINK_KIND_PULL_REQUEST ? 'pull request' : 'issue'
  return `GitHub ${what} ${githubRef(link.url)}: ${linkStateMeta(link.state).label.toLowerCase()}`
}

/** The timeline sentence for a GitHub entry, without the reference. */
export function githubTimelineVerb(action: string, url: string): string {
  const what = isPullRequestURL(url) ? 'pull request' : 'GitHub issue'
  switch (action) {
    case 'created':
      return 'created the GitHub issue'
    case 'unlinked':
      return `unlinked the ${what}`
    default:
      return `linked the ${what}`
  }
}

/**
 * A quick client check before asking the server, which parses strictly:
 * https://github.com/owner/repo/issues/N or /pull/N, nothing after.
 */
export function looksLikeGitHubItemURL(text: string): boolean {
  return ITEM_URL.test(text.trim().replace(/\/$/, ''))
}

/** GitHub's limits, for the counters. */
export const MAX_GITHUB_TITLE = 256
export const MAX_GITHUB_BODY = 65_536

export function utf8Length(s: string): number {
  return new TextEncoder().encode(s).length
}

const LAST_REPO_KEY = 'everstack.issues.github.last-repo'

export type RememberedRepo = { installationId: string; repository: string }

/** The repository last used to create an issue, if storage allows. */
export function readLastRepo(storage: Pick<Storage, 'getItem'> | undefined = safeStorage()): RememberedRepo | null {
  try {
    const raw = storage?.getItem(LAST_REPO_KEY)
    if (!raw) return null
    const v = JSON.parse(raw) as Partial<RememberedRepo>
    return typeof v.installationId === 'string' && typeof v.repository === 'string' ? { installationId: v.installationId, repository: v.repository } : null
  } catch {
    return null
  }
}

export function rememberLastRepo(v: RememberedRepo, storage: Pick<Storage, 'setItem'> | undefined = safeStorage()): void {
  try {
    storage?.setItem(LAST_REPO_KEY, JSON.stringify(v))
  } catch {
    // Storage full or blocked: the picker just starts empty next time.
  }
}

function safeStorage(): Storage | undefined {
  try {
    return typeof window === 'undefined' ? undefined : window.localStorage
  } catch {
    return undefined
  }
}
