/**
 * GitHub repository references, as the admin forms store them. Some forms
 * keep `owner/repo`, some keep the https URL; both parse to the same thing.
 */
export type RepoRef = { owner: string; repo: string; fullName: string }

const GITHUB = 'https://github.com/'

/** `owner/repo` or `https://github.com/owner/repo(.git)`, taken apart. */
export function parseGitHubRepo(value: string): RepoRef | null {
  const raw = value.trim()
  if (!raw) return null
  const path = (raw.startsWith(GITHUB) ? raw.slice(GITHUB.length) : raw)
    .replace(/\.git$/, '')
    .replace(/^\/+|\/+$/g, '')
  if (/^[a-z][a-z0-9+.-]*:/i.test(path)) return null
  const [owner, repo] = path.split('/')
  if (!owner || !repo) return null
  return { owner, repo, fullName: `${owner}/${repo}` }
}

/** The https address of `owner/repo`. */
export const gitHubRepoUrl = (fullName: string) => GITHUB + fullName

/** Whether a typed value is a github.com repository address. */
export function isGitHubRepoUrl(value: string): boolean {
  const raw = value.trim()
  return raw.startsWith(GITHUB) && parseGitHubRepo(raw) !== null
}

/**
 * Where an installation's repository access is changed on GitHub. Built from
 * the account, since the installation message carries no URL of its own.
 */
export function installationSettingsUrl(account: { login: string; type: string; installationId: string }): string | undefined {
  if (!account.installationId || !/^\d+$/.test(account.installationId)) return undefined
  return account.type.toLowerCase() === 'organization' && account.login
    ? `${GITHUB}organizations/${encodeURIComponent(account.login)}/settings/installations/${account.installationId}`
    : `${GITHUB}settings/installations/${account.installationId}`
}
