import { replayBlock } from '@/lib/replay-privacy'
import { useEffect, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { SiDocker, SiGo, SiJavascript, SiTypescript } from '@everstack/ui/icons'
import { ChevronLeft, ChevronRight, Lock, RefreshCw } from 'lucide-react'
import { useHostingKey } from '@/components/layout/shell/hosting-scope'
import { installationSettingsUrl, startGitHubInstall } from '@/components/settings/integrations/github-connect'
import { useMyAccess } from '@/hooks/auth/use-my-access'
import { gitHubId, listGitHubInstallations, listGitHubRepositories, listGitHubBranches, type GitHubRepository } from '@/server/github'
import { BrandMark } from './brand-mark'
import { Retry } from './detail-parts'
import { frameworkFor, FrameworkLogo } from './framework-logo'
import { StartChoice } from './start-choice'
import { githubLink, type Repository, type Start } from './start-options'

const options = { gcTime: 0, retry: false, staleTime: 15_000 } as const
const pageSize = 50

export function useInstallations({ enabled = true, decimalIds = false } = {}) {
  const key = useHostingKey()
  const tenant = key[1]
  const access = useMyAccess()
  const allowed = (permission: string) => access.isSuccess && !access.data.unavailable &&
    (!access.data.enforced || access.data.permissions.includes(permission))
  const read = !!tenant && allowed('agents.read')
  const canConnect = !!tenant && allowed('settings.write') && allowed('agents.write')
  const list = useQuery({
    ...options, enabled: enabled && read, queryKey: ['hosting-installations', ...key],
    queryFn: async ({ signal }) => {
      const accounts = await listGitHubInstallations(tenant!, signal)
      return accounts.filter((account) => (!account.tenantId || account.tenantId === tenant) &&
        (!account.status || account.status === 'active') && account.accountLogin && gitHubId(account.installationId))
    },
    select: (accounts) => decimalIds ? accounts : accounts.filter((account) => Number.isSafeInteger(Number(account.installationId))),
  })
  return { list, canConnect, read, tenant, pending: access.isPending || (read && list.isPending) }
}

export function useRepositories(id: number | string, term: string, page: number) {
  const key = useHostingKey()
  return useQuery({
    ...options, queryKey: ['hosting-repositories', ...key, id, term, page],
    enabled: !!key[1] && !!id,
    queryFn: ({ signal }) => listGitHubRepositories(key[1]!, id, { page, perPage: pageSize, query: term || undefined }, signal),
  })
}

function asRepo(item: GitHubRepository, installationId: number): Repository {
  return { fullName: item.fullName, installationId, private: item.private, language: item.language, branch: item.defaultBranch }
}

// The picker reports languages, but does not inspect package manifests.
const languages = new Map([['typescript', SiTypescript], ['javascript', SiJavascript], ['go', SiGo], ['dockerfile', SiDocker]])

function LanguageMark({ language }: { language?: string }) {
  const Icon = languages.get(language?.toLowerCase() || '')
  if (Icon) return <Icon size={16} color="default" aria-hidden />
  const framework = frameworkFor(language)
  return framework ? <FrameworkLogo framework={framework} className="size-4" /> : null
}

// A pasted public link needs no GitHub connection. If there is a matching
// installation, resolve that exact repository before using private access.
export function usePastedRepository(repo?: Repository) {
  const pasted = !!repo && !repo.installationId
  const { read, list, pending } = useInstallations({ enabled: pasted })
  const [owner, name] = repo?.fullName.toLowerCase().split('/') ?? []
  const account = pasted && read && list.isSuccess && list.data.find((item) => item.accountLogin.toLowerCase() === owner)
  const id = account ? Number(account.installationId) : 0
  const candidates = useRepositories(id, name || '', 1)
  const match = id && candidates.isSuccess && candidates.data.repositories.find((item) =>
    item.fullName.toLowerCase() === repo?.fullName.toLowerCase())
  return { repo: match ? asRepo(match, id) : repo, resolving: pasted && (pending || (!!id && candidates.isPending)) }
}

export function useBranches(repo?: { fullName: string; installationId?: number | string }) {
  const key = useHostingKey()
  const [owner, name] = repo?.fullName.split('/') ?? []
  const id = repo?.installationId
  return useQuery({
    ...options, queryKey: ['hosting-branches', ...key, id, owner, name], enabled: !!id && !!key[1],
    queryFn: ({ signal }) => listGitHubBranches(key[1]!, id!, owner, name, { page: 1, perPage: 100 }, signal),
  })
}

export function GitHubChoices({ query, database, next, focus }: {
  query: string; database?: string; next: Start; focus: () => void
}) {
  const { list, read, pending, canConnect, tenant } = useInstallations()
  const [selected, setSelected] = useState<number>()
  const [page, setPage] = useState(1)
  const [term, setTerm] = useState('')
  const accounts = read && list.isSuccess ? list.data : []
  const account = selected ? accounts.find((row) => Number(row.installationId) === selected) : accounts[0]
  const id = Number(account?.installationId || 0)
  const fullName = githubLink(query)
  const valid = /^[\w./-]{0,256}$/.test(query.trim())
  useEffect(() => {
    setPage(1)
    const timeout = window.setTimeout(() => setTerm(query.trim()), 220)
    return () => window.clearTimeout(timeout)
  }, [query])
  const waiting = term !== query.trim()
  const repos = useRepositories(valid && !fullName && !waiting ? id : 0, valid && !fullName ? term : '', page)
  if (fullName) return <StartChoice icon={<BrandMark name="github" size={18} />}
    title={'Deploy ' + fullName} detail="Choose a branch and review your settings"
    select={() => next({ kind: 'configure', repo: { fullName }, database })} />
  if (pending) return <p className="start-note" role="status">Looking for GitHub connections…</p>
  if (read && list.isError) return <Retry onRetry={list.refetch}>Couldn’t load GitHub connections.</Retry>
  if (!account) return (
    <section className="start-connect">
      <BrandMark name="github" size={34} />
      <h2 className="text-base font-medium text-brand-main-50">Connect GitHub</h2>
      <p>Choose which repositories Everstack can see, or paste a public GitHub repository link above.</p>
      <div className="flex flex-wrap justify-center gap-2">
        <button type="button" className="hosting-control start-primary" disabled={!canConnect}
          onClick={() => startGitHubInstall(tenant ?? undefined)}>Connect GitHub</button>
        <button type="button" className="hosting-control" onClick={focus}>Paste a public repo link</button>
      </div>
      {read ? <button type="button" className="start-quiet" onClick={() => {
        setSelected(undefined)
        void list.refetch()
      }}><RefreshCw size={13} aria-hidden />Check connection</button> :
        <p className="start-meta">Repository browsing requires permission to read GitHub connections.</p>}
      {!canConnect && <p className="start-meta">Ask an owner or admin to connect GitHub.</p>}
    </section>
  )
  const rows = repos.data?.repositories ?? []
  return (
    <>
      <div className="start-note flex items-center gap-2">
        <BrandMark name="github" size={13} />
        {accounts.length > 1 ? <select className="min-w-0 max-w-1/2" aria-label="GitHub account" value={id}
          onChange={(event) => { setSelected(Number(event.target.value)); setPage(1) }}>
          {accounts.map((row) => <option key={row.installationId} value={row.installationId}>{row.accountLogin}</option>)}
        </select> : <span className="truncate">{account.accountLogin}</span>}
        <a className="ml-auto hover:underline" {...replayBlock} href={installationSettingsUrl(account)} target="_blank" rel="noreferrer">
          Change what Everstack can see
        </a>
      </div>
      {!valid ? <p className="start-note">Use a repository name or a GitHub link without credentials.</p>
        : waiting || repos.isPending ? <p className="start-note" role="status">Loading repositories…</p>
        : repos.isError ? <Retry onRetry={repos.refetch}>Couldn’t load repositories.</Retry>
        : rows.length ? rows.map((item) => (
          <StartChoice key={item.fullName} title={item.fullName} icon={<BrandMark name="github" size={16} />}
            detail={[item.language, item.defaultBranch].filter(Boolean).join(' · ') || 'GitHub repository'}
            hint={<span className="flex shrink-0 items-center gap-2">
              {item.private && <Lock size={13} aria-label="Private" />}
              <LanguageMark language={item.language} />
            </span>}
            select={() => next({ kind: 'configure', repo: asRepo(item, id), database })} />
        )) : <p className="start-note">No matching repositories. Try a public GitHub link.</p>}
      {repos.isSuccess && (page > 1 || repos.data.total > pageSize) && <div className="flex items-center justify-end gap-2">
        <button type="button" className="start-quiet" disabled={page === 1} onClick={() => setPage(page - 1)}>
          <ChevronLeft size={14} />Previous
        </button>
        <button type="button" className="start-quiet" disabled={page * pageSize >= repos.data.total}
          onClick={() => setPage(page + 1)}>Next<ChevronRight size={14} />
        </button>
      </div>}
    </>
  )
}
