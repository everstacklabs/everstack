/**
 * The one GitHub repository input: a button that opens a searchable list of
 * the connected account's repositories, with an account switcher, a note
 * when the installation shares selected repositories only, and two exits
 * ("Use a public URL instead", "Configure repository access on GitHub").
 * With no account connected the list is a "Connect GitHub" action. On a
 * plan without private repositories they are listed but cannot be chosen.
 *
 * `RepositoryPickerView` draws; it is fed installations and repositories by
 * the caller. `RepositoryPicker` (repository-field.tsx) feeds it from the
 * agents-service RPCs, and issue create feeds it from its own RPC.
 */
import { useId, useMemo, useState, type KeyboardEvent, type ReactNode } from 'react'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { cn } from '@/lib/utils'
import { replayBlock, replayMask } from '@/lib/replay-privacy'
import { isGitHubRepoUrl, parseGitHubRepo } from './repo'

const { Popover, PopoverContent, PopoverTrigger } = ui

export type PickerAccount = {
  /** The installation id, as a string. */
  id: string
  login: string
  /** The installation shares selected repositories only. */
  limited?: boolean
  /** Where its repository access is changed on GitHub, when known. */
  manageUrl?: string
}

export type PickerRepo = {
  id: string
  fullName: string
  private: boolean
  defaultBranch?: string
  language?: string
}

export type PickerStatus = 'loading' | 'ready' | 'error'

/** The closed field and the popover's own controls share this look. */
export const PICKER_TRIGGER =
  'flex h-8 w-full min-w-0 items-center gap-2 rounded-md bg-[var(--es-control-bg)] px-2 text-left text-[13px] text-brand-main-50 shadow-[inset_0_0_0_0.5px_var(--es-edge)] outline-none transition-colors hover:bg-[var(--es-hover)] focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] disabled:pointer-events-none disabled:opacity-50 data-[state=open]:shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)]'
export const PICKER_POPOVER =
  'es-raised w-[var(--radix-popover-trigger-width)] min-w-[min(340px,calc(100vw-2rem))] overflow-hidden rounded-lg border-0 p-0 text-brand-main-50'
export const PICKER_ROW =
  'flex w-full min-w-0 items-center gap-2 rounded-md px-2 py-1.5 text-left text-[13px] outline-none hover:bg-[var(--es-hover)] focus-visible:bg-[var(--es-hover)] aria-selected:bg-[var(--es-press)]'
export const PICKER_EXIT =
  'flex w-full items-center gap-2 px-3 py-2 text-left text-[13px] text-brand-main-200 outline-none hover:bg-[var(--es-hover)] hover:text-brand-main-50 focus-visible:bg-[var(--es-hover)]'
/** An informational mark on a row (Private, default): neutral, never coloured. */
export const PICKER_TAG =
  'inline-flex h-[18px] shrink-0 items-center gap-1 rounded-full bg-[var(--es-hover)] px-1.5 text-[11px] text-brand-main-300'
const POPOVER_BUTTON =
  'inline-flex h-7 shrink-0 items-center gap-1.5 rounded-md px-2.5 text-xs font-medium text-brand-main-50 shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)] outline-none hover:bg-[var(--es-hover)] focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]'
/** Where GitHub is connected. */
export const CONNECT_GITHUB_HREF = '/settings/integrations?integration=github'
const SEARCH_INPUT =
  'h-9 min-w-0 flex-1 bg-transparent text-[13px] text-brand-main-50 outline-none placeholder:text-brand-main-400'

/** The account's initial in a tile, as GitHub draws an owner without a picture. */
function AccountTile({ login }: { login: string }) {
  return (
    <span aria-hidden className="grid size-[18px] shrink-0 place-items-center rounded bg-[var(--es-press)] text-[10px] font-semibold uppercase text-brand-main-100 shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)]">
      {login.slice(0, 1) || '?'}
    </span>
  )
}

export function VisibilityTag({ isPrivate }: { isPrivate: boolean }) {
  return (
    <span className={PICKER_TAG}>
      <Iconify.Icon aria-hidden icon={isPrivate ? 'lucide:lock' : 'lucide:globe'} className="size-2.5" />
      {isPrivate ? 'Private' : 'Public'}
    </span>
  )
}

/** `owner/` in grey, the name in ink. */
function RepoName({ fullName }: { fullName: string }) {
  const [owner, ...rest] = fullName.split('/')
  return (
    <span className="min-w-0 truncate" {...replayMask}>
      <span className="text-brand-main-300">{owner}/</span>
      {rest.join('/')}
    </span>
  )
}

function SkeletonRows() {
  return (
    <div role="status" aria-label="Loading repositories" className="space-y-1 p-2">
      {['w-40', 'w-52', 'w-32', 'w-44'].map((w) => (
        <div key={w} className="flex items-center gap-2 px-2 py-1.5">
          <span className="size-[18px] shrink-0 rounded bg-[var(--es-skel)]" />
          <span className={cn('h-2.5 rounded bg-[var(--es-skel)]', w)} />
          <span className="ml-auto h-2.5 w-12 rounded bg-[var(--es-skel)]" />
        </div>
      ))}
    </div>
  )
}

/** A typed address, for a repository outside the connected account. */
function UrlEntry({
  value,
  onChange,
  onBack,
  disabled,
  placeholder,
  hint,
}: {
  value: string
  onChange: (url: string) => void
  onBack?: () => void
  disabled?: boolean
  placeholder: string
  hint?: ReactNode
}) {
  const bad = value.trim() !== '' && !isGitHubRepoUrl(value) && !parseGitHubRepo(value)
  return (
    <div className="space-y-1.5">
      <input
        {...replayMask}
        aria-label="Repository URL"
        aria-invalid={bad || undefined}
        value={value}
        disabled={disabled}
        onChange={(event) => onChange(event.target.value)}
        placeholder={placeholder}
        spellCheck={false}
        autoCapitalize="off"
        className={cn(PICKER_TRIGGER, 'font-mono hover:bg-[var(--es-control-bg)] placeholder:text-brand-main-400', bad && 'border border-danger-border')}
      />
      {bad && <p className="text-xs text-danger">Enter a github.com repository address.</p>}
      {!bad && hint && <p className="text-xs text-brand-main-300">{hint}</p>}
      {onBack && (
        <button type="button" onClick={onBack} disabled={disabled} className="inline-flex items-center gap-1.5 text-xs text-brand-main-200 underline decoration-dashed decoration-[var(--es-edge-strong)] underline-offset-4 outline-none hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]">
          <Iconify.Icon aria-hidden icon="lucide:arrow-left" className="size-3" />
          Pick from connected repositories
        </button>
      )}
    </div>
  )
}

export type RepositoryPickerViewProps = {
  /** What the form holds: `owner/repo` or an https URL. Empty when nothing is chosen. */
  value: string
  /** Whether the chosen repository is private, when the caller knows. */
  valuePrivate?: boolean
  /** `undefined` while the installations are loading. */
  accounts: PickerAccount[] | undefined
  /** GitHub (or the gateway) did not answer when asked for the installations. */
  accountsFailed?: boolean
  accountId: string
  onAccountChange: (id: string) => void
  repos: PickerRepo[] | undefined
  status: PickerStatus
  onRetry?: () => void
  onSelect: (repo: PickerRepo, account: PickerAccount) => void
  /** Offers "Use a public URL instead" and takes what is typed. */
  onUrl?: (url: string) => void
  /** Offers "Remove repository" while one is chosen, where the field is optional. */
  onClear?: () => void
  /** The typed address is what the form holds right now. */
  urlMode?: boolean
  onUrlModeChange?: (on: boolean) => void
  urlPlaceholder?: string
  urlHint?: ReactNode
  /**
   * Server-side search: `repos` is then the gateway's answer to `value`.
   * Without it the picker filters the loaded repositories in the browser.
   */
  search?: { value: string; onChange: (value: string) => void }
  /** How many repositories there are (or match the search) when `repos` is one page of them. */
  total?: number
  /**
   * Private repositories are listed but cannot be chosen (the plan does not
   * include them). `hint` says why in a few words; `href` is where to upgrade.
   */
  privateLocked?: { hint: string; href?: string }
  /** A row's trailing note ("not deployable yet"). */
  rowNote?: (repo: PickerRepo) => string | undefined
  rowDisabled?: (repo: PickerRepo) => boolean
  disabled?: boolean
  /** The session composer's small field. */
  compact?: boolean
  placeholder?: string
  /** Said under the list when it is not the connected account's doing. */
  missingAccount?: ReactNode
}

export function RepositoryPickerView({
  value,
  valuePrivate,
  accounts,
  accountsFailed = false,
  accountId,
  onAccountChange,
  repos,
  status,
  onRetry,
  onSelect,
  onUrl,
  onClear,
  urlMode = false,
  onUrlModeChange,
  urlPlaceholder = 'https://github.com/owner/repo',
  urlHint,
  search,
  total,
  privateLocked,
  rowNote,
  rowDisabled,
  disabled,
  compact = false,
  placeholder = 'Select a repository',
  missingAccount,
}: RepositoryPickerViewProps) {
  const [open, setOpen] = useState(false)
  const [localQuery, setLocalQuery] = useState('')
  const [cursor, setCursor] = useState(0)
  const listId = useId()
  const query = search?.value ?? localQuery
  const setQuery = search?.onChange ?? setLocalQuery
  const parsed = parseGitHubRepo(value)
  const account = accounts?.find((item) => item.id === accountId) ?? accounts?.[0]
  const shown = useMemo(() => {
    const term = query.trim().toLowerCase()
    // With server search the list is the gateway's answer, but to what was typed a
    // moment ago: filtering it here too keeps Enter from picking a row that no longer matches.
    if (!term) return repos ?? []
    return (repos ?? []).filter((repo) => repo.fullName.toLowerCase().includes(term))
  }, [repos, query, search])
  const count = Math.max(total ?? 0, repos?.length ?? 0)
  const selected = parsed ? repos?.find((repo) => repo.fullName === parsed.fullName) : undefined
  const isPrivate = selected?.private ?? valuePrivate
  const typeUrl = () => {
    setOpen(false)
    setQuery('')
    onUrlModeChange?.(true)
  }

  if (urlMode && onUrl) {
    return (
      <UrlEntry
        value={value}
        onChange={onUrl}
        disabled={disabled}
        placeholder={urlPlaceholder}
        hint={urlHint}
        onBack={() => onUrlModeChange?.(false)}
      />
    )
  }

  const failed = accountsFailed || status === 'error'
  const unconnected = !failed && accounts !== undefined && accounts.length === 0
  const loading = !failed && !unconnected && (accounts === undefined || status === 'loading')
  const locked = (repo: PickerRepo) => (!!privateLocked && repo.private) || (rowDisabled?.(repo) ?? false)
  const choosable = shown.filter((repo) => !locked(repo))
  const active = choosable.length ? choosable[Math.min(cursor, choosable.length - 1)] : undefined
  const hasLocked = !!privateLocked && shown.some((repo) => repo.private)
  const close = () => {
    setOpen(false)
    setQuery('')
    setCursor(0)
  }
  const choose = (repo: PickerRepo) => {
    if (!account) return
    onSelect(repo, account)
    close()
  }
  // The search field keeps focus; the arrows move a cursor over the rows that can be chosen.
  const onSearchKey = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault()
      if (!choosable.length) return
      const from = Math.min(cursor, choosable.length - 1)
      setCursor((from + (event.key === 'ArrowDown' ? 1 : -1) + choosable.length) % choosable.length)
    } else if (event.key === 'Enter') {
      event.preventDefault()
      if (active) choose(active)
    }
  }

  return (
    <Popover open={open} onOpenChange={(next) => (next ? setOpen(true) : close())}>
      <PopoverTrigger asChild>
        <button type="button" role="combobox" aria-expanded={open} aria-label="Repository" disabled={disabled} className={cn(PICKER_TRIGGER, compact && 'text-xs')}>
          {parsed ? (
            <>
              <AccountTile login={parsed.owner} />
              <RepoName fullName={parsed.fullName} />
              {isPrivate !== undefined && <VisibilityTag isPrivate={isPrivate} />}
            </>
          ) : value.trim() ? (
            <span className="min-w-0 truncate font-mono" {...replayMask}>{value.trim()}</span>
          ) : (
            <>
              <Iconify.Icon aria-hidden icon="mdi:github" className="size-4 shrink-0 text-brand-main-400" />
              <span className="min-w-0 truncate text-brand-main-400">{placeholder}</span>
            </>
          )}
          <Iconify.Icon aria-hidden icon="lucide:chevrons-up-down" className="ml-auto size-3 shrink-0 text-brand-main-400" />
        </button>
      </PopoverTrigger>
      <PopoverContent align="start" sideOffset={6} className={PICKER_POPOVER}>
        {!failed && !unconnected && (
          <div data-search-field className="flex items-center gap-2 px-3 es-rule-b">
            <Iconify.Icon aria-hidden icon="lucide:search" className="size-3.5 shrink-0 text-brand-main-400" />
            <input
              {...replayMask}
              autoFocus
              aria-label="Search repositories"
              aria-controls={listId}
              aria-activedescendant={active ? `${listId}-${active.id}` : undefined}
              value={query}
              onChange={(event) => {
                setQuery(event.target.value)
                setCursor(0)
              }}
              onKeyDown={onSearchKey}
              placeholder="Search repositories"
              spellCheck={false}
              className={SEARCH_INPUT}
            />
            <kbd className="shrink-0 font-mono text-[11px] text-brand-main-400">esc</kbd>
          </div>
        )}
        {accounts && accounts.length > 1 && (
          <div role="tablist" aria-label="GitHub account" className="flex flex-wrap gap-1 px-2 pt-2">
            {accounts.map((item) => (
              <button
                key={item.id}
                type="button"
                role="tab"
                aria-selected={item.id === account?.id}
                onClick={() => {
                  onAccountChange(item.id)
                  setCursor(0)
                }}
                className={cn(
                  'inline-flex h-7 items-center gap-1.5 rounded-md px-2 text-[13px] text-brand-main-300 outline-none hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]',
                  item.id === account?.id && 'bg-[var(--es-press)] font-medium text-brand-main-50 shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)]',
                )}
              >
                <AccountTile login={item.login} />
                <span {...replayMask}>{item.login}</span>
              </button>
            ))}
          </div>
        )}
        {failed ? (
          <div role="alert" className="px-4 py-6 text-center">
            <p className="text-[13px] font-medium text-brand-main-50">Could not load repositories</p>
            <p className="mt-1 text-xs text-brand-main-300">GitHub did not answer in time.{value.trim() ? ' Your selection is kept.' : ''}</p>
            {onRetry && (
              <button type="button" onClick={onRetry} className={cn(POPOVER_BUTTON, 'mt-3')}>
                <Iconify.Icon aria-hidden icon="lucide:rotate-cw" className="size-3" />
                Try again
              </button>
            )}
          </div>
        ) : unconnected ? (
          // Nothing connected: the list is the invitation.
          <div className="px-4 py-6 text-center">
            <Iconify.Icon aria-hidden icon="mdi:github" className="mx-auto size-5 text-brand-main-300" />
            <p className="mt-2 text-[13px] font-medium text-brand-main-50">GitHub is not connected</p>
            <p className="mx-auto mt-1 max-w-[280px] text-xs text-brand-main-300">
              {missingAccount ?? 'Connect it once to pick from your repositories.'}
            </p>
            <div className="mt-3 flex items-center justify-center gap-2">
              <a {...replayBlock} href={CONNECT_GITHUB_HREF} target="_blank" rel="noreferrer" className={POPOVER_BUTTON}>
                Connect GitHub
                <Iconify.Icon aria-hidden icon="lucide:external-link" className="size-3 text-brand-main-400" />
              </a>
              {onRetry && (
                <button type="button" onClick={onRetry} className="inline-flex h-7 items-center rounded-md px-2 text-xs text-brand-main-300 outline-none hover:bg-[var(--es-hover)] hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]">
                  Check again
                </button>
              )}
            </div>
          </div>
        ) : loading ? (
          <SkeletonRows />
        ) : shown.length === 0 ? (
          <div className="px-4 py-6 text-center">
            <p className="text-[13px] font-medium text-brand-main-50" {...replayMask}>
              {query.trim() ? `No repository matches "${query.trim()}"` : 'No repositories are shared with Everstack'}
            </p>
            <p className="mx-auto mt-1 max-w-[280px] text-xs text-brand-main-300">
              It may not be shared with Everstack yet, or it lives in another account.
            </p>
          </div>
        ) : (
          <>
            <p className="px-4 pt-2.5 pb-1 text-xs text-brand-main-300">
              {count.toLocaleString()} {count === 1 ? 'repository' : 'repositories'} {search && query.trim() ? 'found' : 'shared with Everstack'}
              {count > shown.length && `. Showing the first ${shown.length.toLocaleString()}; search to find the rest.`}
            </p>
            <ul id={listId} role="listbox" aria-label="Repositories" className="max-h-64 overflow-auto px-2 pb-2">
              {shown.map((repo) => {
                const off = locked(repo)
                const note = privateLocked && repo.private ? privateLocked.hint : rowNote?.(repo)
                const on = repo.fullName === parsed?.fullName
                const here = repo.id === active?.id
                return (
                  <li key={repo.id}>
                    <button
                      id={`${listId}-${repo.id}`}
                      ref={here ? (node) => node?.scrollIntoView?.({ block: 'nearest' }) : undefined}
                      type="button"
                      role="option"
                      tabIndex={-1}
                      aria-selected={on}
                      aria-disabled={off || undefined}
                      disabled={off}
                      onMouseMove={() => {
                        const at = choosable.indexOf(repo)
                        if (at >= 0 && at !== cursor) setCursor(at)
                      }}
                      onClick={() => choose(repo)}
                      className={cn(PICKER_ROW, here && 'bg-[var(--es-hover)]', off && 'cursor-not-allowed opacity-60 hover:bg-transparent')}
                    >
                      <AccountTile login={repo.fullName} />
                      <RepoName fullName={repo.fullName} />
                      <VisibilityTag isPrivate={repo.private} />
                      <span className="ml-auto shrink-0 pl-2 text-xs text-brand-main-300">{note ?? repo.language}</span>
                      {on && <Iconify.Icon aria-hidden icon="lucide:check" className="size-3.5 shrink-0" />}
                    </button>
                  </li>
                )
              })}
            </ul>
          </>
        )}
        {!failed && !loading && !unconnected && hasLocked && privateLocked && (
          <p className="flex items-start gap-2 bg-[var(--es-control-bg)] px-4 py-2.5 text-xs text-brand-main-300">
            <Iconify.Icon aria-hidden icon="lucide:lock" className="mt-0.5 size-3.5 shrink-0" />
            <span>
              Private repositories need the Build plan or higher. Public repositories work on every plan.{' '}
              {privateLocked.href && (
                <a {...replayBlock} href={privateLocked.href} target="_blank" rel="noreferrer" className="font-medium text-brand-main-100 underline decoration-dashed decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-50">
                  See plans
                </a>
              )}
            </span>
          </p>
        )}
        {!failed && !loading && !unconnected && account?.limited && (
          <p className="flex gap-2 bg-[var(--es-control-bg)] px-4 py-2.5 text-xs text-brand-main-300">
            <Iconify.Icon aria-hidden icon="lucide:info" className="mt-0.5 size-3.5 shrink-0" />
            <span>
              <span {...replayMask}>{account.login}</span> shares selected repositories only. A repository that is missing here has not been shared yet.
            </span>
          </p>
        )}
        {!failed && (onUrl || account?.manageUrl || (onClear && value.trim())) && (
          <div className="py-1 es-rule-t">
            {onClear && value.trim() && (
              <button
                type="button"
                onClick={() => {
                  onClear()
                  close()
                }}
                className={PICKER_EXIT}
              >
                <Iconify.Icon aria-hidden icon="lucide:x" className="size-3.5 text-brand-main-400" />
                Remove repository
              </button>
            )}
            {onUrl && (
              <button type="button" onClick={typeUrl} className={PICKER_EXIT}>
                <Iconify.Icon aria-hidden icon="lucide:link" className="size-3.5 text-brand-main-400" />
                Use a public URL instead
              </button>
            )}
            {account?.manageUrl && (
              <a {...replayBlock} href={account.manageUrl} target="_blank" rel="noreferrer" className={PICKER_EXIT}>
                <Iconify.Icon aria-hidden icon="lucide:sliders-horizontal" className="size-3.5 text-brand-main-400" />
                Configure repository access on GitHub
                <Iconify.Icon aria-hidden icon="lucide:external-link" className="ml-auto size-3.5 text-brand-main-400" />
              </a>
            )}
          </div>
        )}
      </PopoverContent>
    </Popover>
  )
}
