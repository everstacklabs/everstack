import { describe, expect, it } from 'vitest'
import {
  GitHubIssueAccess,
  GitHubLinkKind,
  GitHubLinkState,
  TimelineKind,
  type GitHubIssueInstallation,
} from '@everstack/proto/everstack/issues/v1/issues_pb'
import {
  githubPanelState,
  githubRef,
  githubTimelineVerb,
  linkIcon,
  linkStateMeta,
  linkSummary,
  looksLikeGitHubItemURL,
  readLastRepo,
  rememberLastRepo,
  safeGitHubURL,
  utf8Length,
} from './github'
import { timelineIcon, timelineText } from './timeline'

const inst = (id: number, access: GitHubIssueAccess, extra: Partial<GitHubIssueInstallation> = {}) =>
  ({ installationId: BigInt(id), access, accountLogin: 'acme', fixUrl: '', message: '', ...extra }) as GitHubIssueInstallation

describe('githubPanelState', () => {
  it('is not installed without installations', () => {
    expect(githubPanelState({ access: GitHubIssueAccess.GITHUB_ISSUE_ACCESS_NOT_INSTALLED, installations: [] }).kind).toBe('not-installed')
  })
  it('is ready when any installation is, offering only the ready ones', () => {
    const s = githubPanelState({
      access: GitHubIssueAccess.GITHUB_ISSUE_ACCESS_READY,
      installations: [inst(1, GitHubIssueAccess.GITHUB_ISSUE_ACCESS_APP_LACKS_PERMISSION), inst(2, GitHubIssueAccess.GITHUB_ISSUE_ACCESS_READY)],
    })
    expect(s.kind).toBe('ready')
    expect(s.kind === 'ready' && s.installations.map((i) => i.installationId)).toEqual([2n])
  })
  it('names the first installation problem otherwise', () => {
    const lacks = inst(1, GitHubIssueAccess.GITHUB_ISSUE_ACCESS_APP_LACKS_PERMISSION)
    expect(githubPanelState({ access: lacks.access, installations: [lacks] }).kind).toBe('app-lacks-permission')
    const pending = inst(1, GitHubIssueAccess.GITHUB_ISSUE_ACCESS_INSTALLATION_NOT_APPROVED)
    expect(githubPanelState({ access: pending.access, installations: [pending] }).kind).toBe('not-approved')
    const down = inst(1, GitHubIssueAccess.GITHUB_ISSUE_ACCESS_UNAVAILABLE)
    expect(githubPanelState({ access: down.access, installations: [down] }).kind).toBe('unavailable')
  })
})

describe('links', () => {
  it('reads as owner/repo#n', () => {
    expect(githubRef('https://github.com/acme/api/issues/12')).toBe('acme/api#12')
    expect(githubRef('https://github.com/acme/api/pull/7')).toBe('acme/api#7')
    expect(githubRef('https://evil.com/x')).toBe('https://evil.com/x')
  })
  it('only opens github.com pages', () => {
    expect(safeGitHubURL('https://github.com/organizations/acme/settings/installations/5')).toBeDefined()
    expect(safeGitHubURL('https://github.com.evil.com/x')).toBeUndefined()
    expect(safeGitHubURL('javascript:alert(1)')).toBeUndefined()
    expect(safeGitHubURL('http://github.com/x')).toBeUndefined()
    expect(safeGitHubURL('')).toBeUndefined()
  })
  it('labels and marks states', () => {
    expect(linkStateMeta(GitHubLinkState.GITHUB_LINK_STATE_MERGED).label).toBe('Merged')
    expect(linkStateMeta(GitHubLinkState.GITHUB_LINK_STATE_CLOSED).label).toBe('Closed')
    expect(linkIcon({ kind: GitHubLinkKind.GITHUB_LINK_KIND_PULL_REQUEST, state: GitHubLinkState.GITHUB_LINK_STATE_MERGED })).toBe('lucide:git-merge')
    expect(linkIcon({ kind: GitHubLinkKind.GITHUB_LINK_KIND_ISSUE, state: GitHubLinkState.GITHUB_LINK_STATE_OPEN })).toBe('lucide:circle-dot')
    expect(
      linkSummary({ url: 'https://github.com/acme/api/pull/7', kind: GitHubLinkKind.GITHUB_LINK_KIND_PULL_REQUEST, state: GitHubLinkState.GITHUB_LINK_STATE_MERGED }),
    ).toBe('GitHub pull request acme/api#7: merged')
  })
  it('checks pasted URLs before asking the server', () => {
    expect(looksLikeGitHubItemURL(' https://github.com/acme/api/issues/12/ ')).toBe(true)
    expect(looksLikeGitHubItemURL('https://github.com/acme/api/issues/12#issuecomment-1')).toBe(false)
    expect(looksLikeGitHubItemURL('https://github.com/acme/api/pulls/12')).toBe(false)
  })
  it('counts bytes as the server caps them', () => {
    expect(utf8Length('é')).toBe(2)
  })
})

describe('remembered repository', () => {
  it('round-trips and survives bad storage', () => {
    const store = new Map<string, string>()
    const storage = { getItem: (k: string) => store.get(k) ?? null, setItem: (k: string, v: string) => void store.set(k, v) }
    expect(readLastRepo(storage)).toBeNull()
    rememberLastRepo({ installationId: '501', repository: 'acme/api' }, storage)
    expect(readLastRepo(storage)).toEqual({ installationId: '501', repository: 'acme/api' })
    store.set('everstack.issues.github.last-repo', '{not json')
    expect(readLastRepo(storage)).toBeNull()
    const throwing = {
      getItem: () => {
        throw new Error('blocked')
      },
      setItem: () => {
        throw new Error('blocked')
      },
    }
    expect(readLastRepo(throwing)).toBeNull()
    expect(() => rememberLastRepo({ installationId: '1', repository: 'a/b' }, throwing)).not.toThrow()
  })
})

describe('timeline entries', () => {
  const base = { kind: TimelineKind.GITHUB, fromStatus: '', assignee: '', label: '', deleted: false }
  it('says what happened to which item', () => {
    expect(timelineText({ ...base, action: 'created', url: 'https://github.com/acme/api/issues/12' })).toBe('created the GitHub issue')
    expect(timelineText({ ...base, action: 'linked', url: 'https://github.com/acme/api/pull/7' })).toBe('linked the pull request')
    expect(timelineText({ ...base, action: 'unlinked', url: 'https://github.com/acme/api/issues/3' })).toBe('unlinked the GitHub issue')
    expect(githubTimelineVerb('linked', '')).toBe('linked the GitHub issue')
    expect(timelineIcon({ kind: TimelineKind.GITHUB, action: 'created', deleted: false })).toBe('mdi:github')
  })
})
