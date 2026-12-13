/**
 * The repository picker wired to the connected GitHub account
 * (ListGitHubInstallations, ListGitHubRepositories, ListGitHubBranches), and
 * the branch picker that follows it.
 *
 * Each form keeps its own stored shape: `onChange` hands back both the
 * `owner/repo` name and the https URL with the installation, and the form
 * keeps the one it stores.
 *
 * Private repositories need a paid plan. On a plan without them they are
 * listed but cannot be chosen, and a public one is handed back with
 * installation 0, because the gateway asks for the plan whenever a clone
 * carries an installation.
 */
import { useMemo, useState, type ReactNode } from 'react'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { useGitHubAllRepositories, useGitHubBranches, useGitHubInstallations } from '@/hooks/integrations/use-github'
import { usePrivateRepos, type PrivateRepoAccess } from '@/hooks/integrations/use-private-repos'
import { cloneInstallationId } from '@/lib/private-repo-plan'
import { cn } from '@/lib/utils'
import { replayMask } from '@/lib/replay-privacy'
import { gitHubRepoUrl, installationSettingsUrl, parseGitHubRepo } from './repo'
import {
  PICKER_EXIT,
  PICKER_POPOVER,
  PICKER_ROW,
  PICKER_TAG,
  PICKER_TRIGGER,
  RepositoryPickerView,
  type PickerAccount,
  type PickerRepo,
  type PickerStatus,
} from './repository-picker'

const { Popover, PopoverContent, PopoverTrigger } = ui

const BRANCH_PAGE = { page: 1, perPage: 100 } as const

type Refetchable = { refetch?: () => unknown; isError?: boolean; isLoading: boolean }

/**
 * The connected accounts and one account's repositories. Every page the
 * installation shares is loaded (the gateway's `query` only filters the page
 * it fetched), so the picker searches all of them in the browser.
 */
export function useRepositorySource(installationId: number) {
  const installations = useGitHubInstallations() as ReturnType<typeof useGitHubInstallations> & Refetchable
  const repositories = useGitHubAllRepositories(installationId)
  const accounts: PickerAccount[] | undefined = useMemo(
    () =>
      installations.data?.map((item) => ({
        id: String(item.installationId),
        login: item.accountLogin,
        limited: item.repositorySelection === 'selected',
        manageUrl: installationSettingsUrl({ login: item.accountLogin, type: item.accountType ?? '', installationId: String(item.installationId) }),
      })) ?? (installations.isLoading ? undefined : []),
    [installations.data, installations.isLoading],
  )
  const listed = repositories.repositories
  const repos: PickerRepo[] | undefined = useMemo(
    () =>
      listed?.map((repo) => ({
        id: String(repo.id),
        fullName: repo.fullName,
        private: repo.private,
        defaultBranch: repo.defaultBranch,
        language: repo.language,
      })),
    // The hook hands back a new array each render; its length and total say when it changed.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [listed?.length, repositories.total, installationId],
  )
  const status: PickerStatus = repositories.isError ? 'error' : repositories.isLoading ? 'loading' : 'ready'
  return {
    accounts,
    accountsFailed: installations.isError === true,
    repos: repos ?? (status === 'ready' ? [] : undefined),
    status,
    retry: () => {
      void installations.refetch?.()
      if (installationId > 0) repositories.refetch()
    },
  }
}

export type PickedRepository = {
  /** `owner/repo`. */
  fullName: string
  /** `https://github.com/owner/repo`. */
  url: string
  /**
   * The installation to store and send with the clone. 0 when the plan has
   * no private repositories: the repository is public and is cloned as such.
   */
  installationId: number
  /** The installation the repository was listed under, whatever the plan. */
  accountId: number
  private: boolean
  defaultBranch: string
}

export function RepositoryPicker({
  value,
  installationId,
  onChange,
  onUrlChange,
  onClear,
  fixedInstallation = false,
  privateRepos,
  rowNote,
  rowDisabled,
  disabled,
  compact,
  placeholder,
  urlPlaceholder,
  urlHint,
  missingAccount,
}: {
  /** `owner/repo` or an https URL, as the form stores it. */
  value: string
  /** The installation the form holds, if it holds one. */
  installationId?: number
  onChange: (repo: PickedRepository) => void
  /**
   * Offers "Use a public URL instead" and takes what is typed. A typed
   * address is cloned without an installation, so only where public
   * repositories are allowed.
   */
  onUrlChange?: (url: string) => void
  /** Offers "Remove repository" while one is chosen, where the field is optional. */
  onClear?: () => void
  /** Only the given installation's repositories: no account switcher. */
  fixedInstallation?: boolean
  /**
   * Whether private repositories can be chosen. Left out, the instance's
   * plan decides; `false` turns the plan check off (issue create).
   */
  privateRepos?: PrivateRepoAccess | false
  rowNote?: (repo: PickerRepo) => string | undefined
  rowDisabled?: (repo: PickerRepo) => boolean
  disabled?: boolean
  compact?: boolean
  placeholder?: string
  urlPlaceholder?: string
  urlHint?: ReactNode
  missingAccount?: ReactNode
}) {
  const held = installationId && installationId > 0 ? installationId : 0
  // The account being browsed. It follows the form's installation until the
  // person switches account, and is never written to the form by browsing.
  const [browsing, setBrowsing] = useState('')
  const [typing, setTyping] = useState<boolean>()
  const installations = useGitHubInstallations().data
  // A stored repository without an installation (a public one on a plan
  // without private repositories) opens on its owner's account.
  const owner = parseGitHubRepo(value)?.owner.toLowerCase()
  const owned = installations?.find((item) => item.accountLogin.toLowerCase() === owner)?.installationId ?? 0
  const first = installations?.[0]?.installationId ?? 0
  const active = fixedInstallation ? held : Number(browsing) || held || owned || first
  const source = useRepositorySource(active)
  const plan = usePrivateRepos()
  const access = privateRepos === false ? undefined : (privateRepos ?? plan)
  const accounts = fixedInstallation ? source.accounts?.filter((item) => item.id === String(held)) : source.accounts
  // A typed address stays on screen when there is no account to browse.
  const urlMode = !!onUrlChange && (typing ?? (accounts?.length === 0 && value.trim() !== ''))
  return (
    <RepositoryPickerView
      value={value}
      accounts={accounts}
      accountsFailed={source.accountsFailed}
      accountId={String(active || '')}
      onAccountChange={setBrowsing}
      repos={source.repos}
      status={active > 0 ? source.status : 'ready'}
      onRetry={source.retry}
      onSelect={(repo, account) =>
        onChange({
          fullName: repo.fullName,
          url: gitHubRepoUrl(repo.fullName),
          installationId: access ? cloneInstallationId(Number(account.id), access.allowed) : Number(account.id),
          accountId: Number(account.id),
          private: repo.private,
          defaultBranch: repo.defaultBranch ?? '',
        })
      }
      onUrl={onUrlChange}
      onClear={onClear}
      urlMode={urlMode}
      onUrlModeChange={setTyping}
      privateLocked={access && !access.allowed ? { hint: access.hint, href: access.upgradeUrl } : undefined}
      rowNote={rowNote}
      rowDisabled={rowDisabled}
      disabled={disabled}
      compact={compact}
      placeholder={placeholder}
      urlPlaceholder={urlPlaceholder}
      urlHint={urlHint}
      missingAccount={missingAccount}
    />
  )
}

/**
 * The branch of a chosen repository. Empty means the default branch. With
 * `allowRef` a tag or commit SHA can be typed; without an installation to
 * list branches from, it is a plain field.
 */
export function BranchPicker({
  installationId,
  repo,
  value,
  onChange,
  defaultBranch,
  allowRef = false,
  disabled,
  compact,
  emptyLabel = 'Default branch',
}: {
  /**
   * The installation the form holds. 0 (a public repository on a plan
   * without private ones) lists from the owner's connected account.
   */
  installationId: number
  /** `owner/repo` or an https URL. */
  repo: string
  value: string
  onChange: (branch: string) => void
  /** Marked "default" in the list, when the caller knows it. */
  defaultBranch?: string
  allowRef?: boolean
  disabled?: boolean
  compact?: boolean
  emptyLabel?: string
}) {
  const parsed = parseGitHubRepo(repo)
  const installations = useGitHubInstallations().data
  const owner = parsed?.owner.toLowerCase()
  const from = installationId > 0 ? installationId : (installations?.find((item) => item.accountLogin.toLowerCase() === owner)?.installationId ?? 0)
  const listing = from > 0 && !!parsed
  const branches = useGitHubBranches(listing ? from : 0, parsed?.owner ?? '', parsed?.repo ?? '', BRANCH_PAGE) as ReturnType<typeof useGitHubBranches> & Refetchable
  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState('')
  const rows = useMemo(() => {
    const all = (branches.data ?? []).slice().sort((a, b) => Number(b.name === defaultBranch) - Number(a.name === defaultBranch))
    const term = query.trim().toLowerCase()
    return term ? all.filter((branch) => branch.name.toLowerCase().includes(term)) : all
  }, [branches.data, defaultBranch, query])
  const typed = query.trim()
  const pick = (next: string) => {
    onChange(next)
    setOpen(false)
    setQuery('')
  }

  if (!listing) {
    return (
      <input
        {...replayMask}
        aria-label={allowRef ? 'Branch, tag or SHA' : 'Branch'}
        value={value}
        disabled={disabled}
        onChange={(event) => onChange(event.target.value)}
        placeholder={allowRef ? 'HEAD' : 'The default branch'}
        spellCheck={false}
        autoCapitalize="off"
        className={cn(PICKER_TRIGGER, 'font-mono hover:bg-[var(--es-control-bg)] placeholder:text-brand-main-400', compact && 'text-xs')}
      />
    )
  }

  return (
    <Popover open={open} onOpenChange={(next) => { setOpen(next); if (!next) setQuery('') }}>
      <PopoverTrigger asChild>
        <button type="button" role="combobox" aria-expanded={open} aria-label={allowRef ? 'Branch, tag or SHA' : 'Branch'} disabled={disabled} className={cn(PICKER_TRIGGER, compact && 'text-xs')}>
          <Iconify.Icon aria-hidden icon="lucide:git-branch" className="size-3.5 shrink-0 text-brand-main-400" />
          {value ? (
            <span className="min-w-0 truncate font-mono" {...replayMask}>{value}</span>
          ) : (
            <span className="min-w-0 truncate text-brand-main-300">{emptyLabel}</span>
          )}
          {value && value === defaultBranch && <span className={PICKER_TAG}>default</span>}
          <Iconify.Icon aria-hidden icon="lucide:chevrons-up-down" className="ml-auto size-3 shrink-0 text-brand-main-400" />
        </button>
      </PopoverTrigger>
      <PopoverContent align="start" sideOffset={6} className={cn(PICKER_POPOVER, 'min-w-[min(280px,calc(100vw-2rem))]')}>
        <div className="flex items-center gap-2 px-3 es-rule-b">
          <Iconify.Icon aria-hidden icon="lucide:search" className="size-3.5 shrink-0 text-brand-main-400" />
          <input
            {...replayMask}
            autoFocus
            aria-label={allowRef ? 'Find a branch, or type a tag or SHA' : 'Find a branch'}
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            onKeyDown={(event) => {
              if (event.key !== 'Enter') return
              event.preventDefault()
              const exact = rows.find((branch) => branch.name === typed)
              if (exact) pick(exact.name)
              else if (allowRef && typed) pick(typed)
              else if (rows.length === 1) pick(rows[0].name)
            }}
            placeholder={allowRef ? 'Find a branch, or type a tag or SHA' : 'Find a branch'}
            spellCheck={false}
            className="h-9 min-w-0 flex-1 bg-transparent text-[13px] text-brand-main-50 outline-none placeholder:text-brand-main-400"
          />
        </div>
        {branches.isError ? (
          <div role="alert" className="px-4 py-5 text-center">
            <p className="text-[13px] font-medium text-brand-main-50">Could not load branches</p>
            <p className="mt-1 text-xs text-brand-main-300">GitHub did not answer in time.{value ? ' Your selection is kept.' : ''}</p>
            <button type="button" onClick={() => void branches.refetch?.()} className="mt-3 inline-flex h-7 items-center gap-1.5 rounded-md px-2.5 text-xs font-medium text-brand-main-50 shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)] outline-none hover:bg-[var(--es-hover)] focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]">
              <Iconify.Icon aria-hidden icon="lucide:rotate-cw" className="size-3" />
              Try again
            </button>
          </div>
        ) : branches.isLoading ? (
          <div role="status" aria-label="Loading branches" className="space-y-1 p-2">
            {['w-24', 'w-36', 'w-28'].map((w) => (
              <div key={w} className="flex items-center gap-2 px-2 py-1.5">
                <span className={cn('h-2.5 rounded bg-[var(--es-skel)]', w)} />
                <span className="ml-auto h-2.5 w-14 rounded bg-[var(--es-skel)]" />
              </div>
            ))}
          </div>
        ) : (
          <ul role="listbox" aria-label="Branches" className="max-h-60 overflow-auto p-2">
            {!typed && (
              <li>
                <button type="button" role="option" aria-selected={!value} onClick={() => pick('')} className={PICKER_ROW}>
                  <Iconify.Icon aria-hidden icon="lucide:git-branch" className="size-3.5 shrink-0 text-brand-main-400" />
                  <span className="text-brand-main-200">{emptyLabel}</span>
                  {!value && <Iconify.Icon aria-hidden icon="lucide:check" className="ml-auto size-3.5 shrink-0" />}
                </button>
              </li>
            )}
            {rows.map((branch) => (
              <li key={branch.name}>
                <button type="button" role="option" aria-selected={branch.name === value} onClick={() => pick(branch.name)} className={PICKER_ROW}>
                  <Iconify.Icon aria-hidden icon="lucide:git-branch" className="size-3.5 shrink-0 text-brand-main-400" />
                  <span className="min-w-0 truncate font-mono" {...replayMask}>{branch.name}</span>
                  {branch.name === defaultBranch && <span className={PICKER_TAG}>default</span>}
                  {branch.protected && (
                    <span className={PICKER_TAG}>
                      <Iconify.Icon aria-hidden icon="lucide:lock" className="size-2.5" />
                      protected
                    </span>
                  )}
                  <span className="ml-auto shrink-0 pl-2 font-mono text-xs text-brand-main-400">{branch.commitSha?.slice(0, 8)}</span>
                  {branch.name === value && <Iconify.Icon aria-hidden icon="lucide:check" className="size-3.5 shrink-0" />}
                </button>
              </li>
            ))}
            {/* A branch held by the form may be past the first page. */}
            {!typed && value && !rows.some((branch) => branch.name === value) && (
              <li>
                <button type="button" role="option" aria-selected onClick={() => pick(value)} className={PICKER_ROW}>
                  <Iconify.Icon aria-hidden icon="lucide:git-branch" className="size-3.5 shrink-0 text-brand-main-400" />
                  <span className="min-w-0 truncate font-mono" {...replayMask}>{value}</span>
                  <Iconify.Icon aria-hidden icon="lucide:check" className="ml-auto size-3.5 shrink-0" />
                </button>
              </li>
            )}
            {typed && rows.length === 0 && !allowRef && <li className="px-2 py-3 text-center text-xs text-brand-main-300">No branch matches.</li>}
          </ul>
        )}
        {allowRef && typed && !rows.some((branch) => branch.name === typed) && (
          <div className="py-1 es-rule-t">
            <button type="button" onClick={() => pick(typed)} className={PICKER_EXIT}>
              <Iconify.Icon aria-hidden icon="lucide:hash" className="size-3.5 text-brand-main-400" />
              <span>Use tag or commit <span className="font-mono text-brand-main-50" {...replayMask}>{typed}</span></span>
            </button>
          </div>
        )}
      </PopoverContent>
    </Popover>
  )
}
