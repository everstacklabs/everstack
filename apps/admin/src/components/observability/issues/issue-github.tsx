import { useEffect, useMemo, useState, type FormEvent } from 'react'
import { Link } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { toast } from '@everstack/ui/components'
import { Lock, Globe, X, ExternalLink, RefreshCw } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import type { GitHubIssueInstallation, GitHubIssueRepository, GitHubLink } from '@everstack/proto/everstack/issues/v1/issues_pb'
import { evaluationInputClass, evaluationTextareaClass } from '@/components/evaluations/evaluation-form'
import { ConfirmDialog } from '@/components/observability/metrics/dashboard-dialogs'
import { replayBlock } from '@/lib/replay-privacy'
import {
  useCreateGitHubIssue,
  useGitHubIssueAccess,
  useGitHubIssuePreview,
  useGitHubIssueRepositories,
  useLinkGitHubIssue,
  useRecheckGitHubIssueAccess,
  useUnlinkGitHubIssue,
} from '@/hooks/observability/use-issue-github'
import {
  MAX_GITHUB_BODY,
  MAX_GITHUB_TITLE,
  githubPanelState,
  githubRef,
  githubRefParts,
  linkIcon,
  linkStateMeta,
  linkSummary,
  looksLikeGitHubItemURL,
  readLastRepo,
  rememberLastRepo,
  safeGitHubURL,
  utf8Length,
  type GitHubPanelState,
} from './github'

const {
  Button,
  Checkbox,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Input,
  Label,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Textarea,
} = ui

const ACTION_BUTTON =
  'h-7 w-full justify-center border-brand-main-600 bg-brand-main-800 text-xs text-brand-main-100 hover:bg-brand-main-700'
const MUTED = 'text-[11px] leading-relaxed text-white/50 light:text-black/50'

/** A GitHub link's state as a small chip: Open, Closed or Merged. */
export function GitHubStateBadge({ link, className }: { link: Pick<GitHubLink, 'state'>; className?: string }) {
  const meta = linkStateMeta(link.state)
  return (
    <span
      className={cn(
        'inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded border border-brand-main-700 bg-brand-main-800/40 px-1.5 py-0.5 text-[10px] font-medium',
        meta.text,
        className,
      )}
    >
      <span className={cn('size-1.5 rounded-full', meta.dot)} aria-hidden />
      {meta.label}
    </span>
  )
}

/** The list row's GitHub mark: the icon and the primary link's state. */
export function GitHubRowMark({ link }: { link?: GitHubLink }) {
  if (!link) return null
  const meta = linkStateMeta(link.state)
  return (
    <span {...replayBlock} className="flex shrink-0 items-center gap-1 text-[11px] text-white/45 light:text-black/45" title={linkSummary(link)}>
      <Iconify.Icon icon="mdi:github" className="size-3.5 text-white/55 light:text-black/55" />
      <span className={cn('size-1.5 rounded-full', meta.dot)} aria-hidden />
      <span className={meta.text}>{meta.label}</span>
    </span>
  )
}

function CheckAgain({ onClick, pending }: { onClick: () => void; pending: boolean }) {
  return (
    <button
      type="button"
      onClick={onClick}
      disabled={pending}
      className="inline-flex items-center gap-1 text-[11px] text-white/45 hover:text-white/75 disabled:opacity-50 light:text-black/45 light:hover:text-black/75"
    >
      <RefreshCw className={cn('size-3', pending && 'animate-spin')} />
      {pending ? 'Checking…' : 'Check again'}
    </button>
  )
}

/** What to do when the workspace cannot create issues yet. */
function AccessPrompt({ state, onRecheck, rechecking }: { state: GitHubPanelState; onRecheck: () => void; rechecking: boolean }) {
  if (state.kind === 'not-installed') {
    return (
      <div className="space-y-2">
        <p className={MUTED}>Install the GitHub App to create and link GitHub issues in your own repositories.</p>
        <Button asChild variant="outline" size="sm" className={ACTION_BUTTON}>
          <Link to="/settings/integrations">Install the GitHub App</Link>
        </Button>
      </div>
    )
  }
  if (state.kind === 'ready') return null
  const inst = state.installation
  const fix = safeGitHubURL(inst?.fixUrl)
  const label =
    state.kind === 'app-lacks-permission' ? 'Grant issue access' : state.kind === 'not-approved' ? 'Approve the new permission' : undefined
  return (
    <div className="space-y-2">
      <p className={MUTED}>{inst?.message || 'GitHub could not be checked. Try again in a minute.'}</p>
      {label && fix && (
        <Button asChild variant="outline" size="sm" className={ACTION_BUTTON}>
          <a {...replayBlock} href={fix} target="_blank" rel="noopener noreferrer">
            {label}
            <ExternalLink className="ml-1 size-3" />
          </a>
        </Button>
      )}
      <CheckAgain onClick={onRecheck} pending={rechecking} />
    </div>
  )
}

/** owner/repo#12 with only the repository truncating, so the number stays visible. */
function RefLabel({ url }: { url: string }) {
  const parts = githubRefParts(url)
  if (!parts) return <span className="truncate">{url}</span>
  return (
    <span className="flex min-w-0 items-baseline">
      <span className="truncate">{parts.repository}</span>
      <span className="shrink-0">#{parts.number}</span>
    </span>
  )
}

function LinkedItem({ link, canWrite }: { link: GitHubLink; canWrite: boolean }) {
  const unlink = useUnlinkGitHubIssue()
  const [confirming, setConfirming] = useState(false)
  const href = safeGitHubURL(link.url)
  const ref = 'min-w-0 font-mono text-[11px] text-white/75 light:text-black/75'
  return (
    <li className="group flex items-start gap-2">
      <Iconify.Icon icon={linkIcon(link)} className={cn('mt-0.5 size-3.5 shrink-0', linkStateMeta(link.state).text)} />
      <div className="min-w-0 flex-1">
        <div className="flex min-w-0 items-center gap-2">
          {href ? (
            <a {...replayBlock} href={href} target="_blank" rel="noopener noreferrer" className={cn(ref, 'flex hover:text-white hover:underline light:hover:text-black')}>
              <RefLabel url={link.url} />
            </a>
          ) : (
            <span className={cn(ref, 'flex')}>
              <RefLabel url={link.url} />
            </span>
          )}
          <GitHubStateBadge link={link} />
        </div>
        {link.stateReason === 'moved' && (
          <div className="mt-0.5 text-[10px] text-warning">Moved on GitHub; this link no longer updates.</div>
        )}
        {link.title && (
          <div {...replayBlock} className="mt-0.5 truncate text-[11px] text-white/50 light:text-black/50" title={link.title}>
            {link.title}
          </div>
        )}
      </div>
      {canWrite && (
        <button
          {...replayBlock}
          type="button"
          onClick={() => setConfirming(true)}
          aria-label={`Unlink ${githubRef(link.url)}`}
          className="mt-0.5 shrink-0 rounded text-white/30 opacity-0 hover:text-white/75 focus:opacity-100 group-hover:opacity-100 light:text-black/30 light:hover:text-black/75"
        >
          <X className="size-3.5" />
        </button>
      )}
      <ConfirmDialog
        open={confirming}
        onOpenChange={setConfirming}
        heading={`Unlink ${githubRef(link.url)}?`}
        body="The GitHub issue stays as it is on GitHub. The timeline records the unlink."
        confirmLabel="Unlink"
        pendingLabel="Unlinking…"
        pending={unlink.isPending}
        destructive
        onConfirm={() => unlink.mutate({ id: link.id }, { onSettled: () => setConfirming(false) })}
      />
    </li>
  )
}

function LinkExistingForm({ fingerprint, onDone }: { fingerprint: string; onDone: () => void }) {
  const [url, setUrl] = useState('')
  const link = useLinkGitHubIssue()
  const valid = looksLikeGitHubItemURL(url)
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (!valid) return
    link.mutate(
      { fingerprint, url: url.trim() },
      {
        onSuccess: (res) => {
          toast.success(res.alreadyLinked ? 'Already linked' : `Linked ${githubRef(res.link?.url ?? url)}`)
          setUrl('')
          onDone()
        },
      },
    )
  }
  return (
    <form onSubmit={submit} className="space-y-1.5">
      <Label htmlFor="github-link-url" className="text-[11px] text-white/60 light:text-black/60">
        Issue or pull request URL
      </Label>
      <div className="flex gap-1.5">
        <Input
          id="github-link-url"
          autoFocus
          value={url}
          onChange={(e) => setUrl(e.target.value)}
          onKeyDown={(e) => e.key === 'Escape' && onDone()}
          placeholder="https://github.com/owner/repo/issues/123"
          className={cn(evaluationInputClass, 'h-7 text-xs')}
        />
        <Button type="submit" size="sm" className="h-7 px-3 text-xs" disabled={!valid || link.isPending}>
          {link.isPending ? 'Linking…' : 'Link'}
        </Button>
      </div>
      {url.trim() !== '' && !valid && (
        <p className="text-[10px] text-white/40 light:text-black/40">A github.com issue or pull request URL, with nothing after the number.</p>
      )}
    </form>
  )
}

/**
 * The issue's GitHub panel: the access state with the action that fixes it,
 * create and link when ready, and the linked issues and pull requests.
 */
export function IssueGitHubPanel({ fingerprint, links }: { fingerprint: string; links: readonly GitHubLink[] }) {
  const access = useGitHubIssueAccess()
  const recheck = useRecheckGitHubIssueAccess()
  const [creating, setCreating] = useState(false)
  const [linking, setLinking] = useState(false)
  const state = access.data ? githubPanelState(access.data) : undefined
  const canWrite = access.data?.canWrite ?? false

  return (
    <div className="space-y-3">
      {access.isPending && <div className="h-4 w-2/3 animate-pulse rounded bg-brand-main-800/60" aria-busy="true" />}
      {access.isError && (
        <div className="space-y-1">
          <p className={MUTED}>Could not check GitHub access.</p>
          <CheckAgain onClick={() => void access.refetch()} pending={access.isFetching} />
        </div>
      )}
      {state && state.kind !== 'ready' && (
        <AccessPrompt state={state} onRecheck={() => recheck.mutate()} rechecking={recheck.isPending} />
      )}
      {state?.kind === 'ready' && (
        <div className="space-y-2">
          {canWrite ? (
            <div className="grid grid-cols-2 gap-1.5">
              <Button variant="outline" size="sm" className={ACTION_BUTTON} onClick={() => setCreating(true)}>
                Create GitHub issue
              </Button>
              <Button variant="outline" size="sm" className={ACTION_BUTTON} onClick={() => setLinking((v) => !v)}>
                Link existing
              </Button>
            </div>
          ) : (
            <p className={MUTED}>Workspace members, admins and owners can create and link GitHub issues.</p>
          )}
          {linking && canWrite && <LinkExistingForm fingerprint={fingerprint} onDone={() => setLinking(false)} />}
        </div>
      )}
      {links.length > 0 ? (
        <ul className="space-y-2" aria-label="Linked GitHub issues">
          {links.map((l) => (
            <LinkedItem key={l.id} link={l} canWrite={canWrite} />
          ))}
        </ul>
      ) : (
        state?.kind === 'ready' && <p className="text-[11px] text-white/35 light:text-black/35">No linked GitHub issues yet.</p>
      )}
      {state?.kind === 'ready' && creating && (
        <CreateGitHubIssueDialog
          open={creating}
          onOpenChange={setCreating}
          fingerprint={fingerprint}
          installations={state.installations}
          consoleLinkAvailable={access.data?.consoleLinkAvailable ?? false}
        />
      )}
    </div>
  )
}

function RepoList({
  repos,
  selected,
  onSelect,
}: {
  repos: readonly GitHubIssueRepository[]
  selected: string
  onSelect: (fullName: string) => void
}) {
  const [filter, setFilter] = useState('')
  const shown = useMemo(() => {
    const f = filter.trim().toLowerCase()
    return f ? repos.filter((r) => r.fullName.toLowerCase().includes(f)) : repos
  }, [repos, filter])
  return (
    <div className="overflow-hidden rounded-md border border-brand-main-600">
      {repos.length > 6 && (
        <Input
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
          placeholder="Filter repositories"
          aria-label="Filter repositories"
          className="h-8 rounded-none border-0 border-b border-brand-main-700 bg-brand-main-900/60 text-xs text-white focus-visible:ring-0 light:bg-white light:text-brand-main-50"
        />
      )}
      <ul role="listbox" aria-label="Repository" className="max-h-44 overflow-auto">
        {shown.map((r) => {
          const active = r.fullName === selected
          return (
            <li key={r.id.toString()}>
              <button
                type="button"
                role="option"
                aria-selected={active}
                onClick={() => onSelect(r.fullName)}
                className={cn(
                  'flex w-full items-center gap-2 px-3 py-1.5 text-left text-xs',
                  active
                    ? 'bg-brand-secondary-600/20 text-brand-secondary-200 light:text-brand-secondary-700'
                    : 'text-white/75 hover:bg-brand-main-800/60 light:text-black/75',
                )}
              >
                {r.private ? (
                  <Lock className="size-3 shrink-0 text-white/40 light:text-black/40" />
                ) : (
                  <Globe className="size-3 shrink-0 text-warning" />
                )}
                <span className="truncate font-mono">{r.fullName}</span>
                <span className={cn('ml-auto shrink-0 text-[10px]', r.private ? 'text-white/35 light:text-black/35' : 'text-warning')}>
                  {r.private ? 'Private' : 'Public'}
                </span>
              </button>
            </li>
          )
        })}
        {shown.length === 0 && <li className="px-3 py-2 text-xs text-white/40 light:text-black/40">No repositories match.</li>}
      </ul>
    </div>
  )
}

/**
 * Create a GitHub issue: pick one of the installation's repositories (the
 * last one used is remembered), edit the server's prefilled title and body,
 * and confirm when the repository is public. The server scrubs the body
 * again before posting it.
 */
export function CreateGitHubIssueDialog({
  open,
  onOpenChange,
  fingerprint,
  installations,
  consoleLinkAvailable,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  fingerprint: string
  installations: readonly GitHubIssueInstallation[]
  consoleLinkAvailable: boolean
}) {
  const last = useMemo(() => readLastRepo(), [])
  const initialInstallation =
    installations.find((i) => i.installationId.toString() === last?.installationId) ?? installations[0]
  const [installationId, setInstallationId] = useState<bigint | undefined>(initialInstallation?.installationId)
  const [repository, setRepository] = useState('')
  const [title, setTitle] = useState('')
  const [body, setBody] = useState('')
  const [confirmPublic, setConfirmPublic] = useState(false)
  const preview = useGitHubIssuePreview(fingerprint, open)
  const repos = useGitHubIssueRepositories(installationId, open)
  const create = useCreateGitHubIssue()

  useEffect(() => {
    if (preview.data) {
      setTitle(preview.data.title)
      setBody(preview.data.body)
    }
  }, [preview.data])

  // Preselect the remembered repository when this installation still has it.
  useEffect(() => {
    if (!repos.data || repository) return
    if (last && last.installationId === installationId?.toString() && repos.data.repositories.some((r) => r.fullName === last.repository)) {
      setRepository(last.repository)
    }
  }, [repos.data, last, installationId, repository])

  const repo = repos.data?.repositories.find((r) => r.fullName === repository)
  const isPublic = repo !== undefined && !repo.private
  const titleLen = [...title.trim()].length
  const bodyBytes = utf8Length(body)
  const ready =
    !!repo && installationId !== undefined && titleLen > 0 && titleLen <= MAX_GITHUB_TITLE && bodyBytes <= MAX_GITHUB_BODY && (!isPublic || confirmPublic)

  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (!ready || installationId === undefined) return
    create.mutate(
      { fingerprint, installationId, repository, title: title.trim(), body, confirmPublic: isPublic && confirmPublic },
      {
        onSuccess: (link) => {
          rememberLastRepo({ installationId: installationId.toString(), repository })
          const href = safeGitHubURL(link?.url)
          toast.success(`Created ${link ? githubRef(link.url) : 'the GitHub issue'}`, {
            action: href ? { label: 'Open', onClick: () => window.open(href, '_blank', 'noopener,noreferrer') } : undefined,
          })
          onOpenChange(false)
        },
      },
    )
  }

  return (
    <Dialog open={open} onOpenChange={(next) => !create.isPending && onOpenChange(next)}>
      <DialogContent className="w-[680px] max-w-[calc(100vw-2rem)] sm:max-w-[680px] border-brand-main-600 bg-brand-main-900 text-white light:text-brand-main-50">
        <form onSubmit={submit} className="space-y-4">
          <DialogHeader>
            <DialogTitle>Create GitHub issue</DialogTitle>
            <DialogDescription className="text-xs text-white/50 light:text-black/50">
              Posted to your repository through the GitHub App, and linked to this issue. Common credentials and personal data
              are removed. Review the text before posting.
            </DialogDescription>
          </DialogHeader>

          {installations.length > 1 && (
            <div className="space-y-1.5">
              <Label className="text-brand-main-200">Account</Label>
              <Select
                value={installationId?.toString()}
                onValueChange={(v) => {
                  setInstallationId(BigInt(v))
                  setRepository('')
                  setConfirmPublic(false)
                }}
              >
                <SelectTrigger className="h-9 border-brand-main-600 bg-brand-main-900/60 text-sm text-white light:bg-white light:text-brand-main-50">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent className="border-brand-main-600 bg-brand-main-900">
                  {installations.map((i) => (
                    <SelectItem key={i.installationId.toString()} value={i.installationId.toString()}>
                      {i.accountLogin}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          )}

          <div className="space-y-1.5">
            <Label className="text-brand-main-200">Repository</Label>
            {repos.isPending && <div className="h-24 animate-pulse rounded-md bg-brand-main-800/40" />}
            {repos.isError && <p className="text-xs text-danger">Could not list the repositories. Close and try again.</p>}
            {repos.data && repos.data.repositories.length === 0 && (
              <p className={MUTED}>This installation has no repositories selected. Add one to the installation on GitHub.</p>
            )}
            {repos.data && repos.data.repositories.length > 0 && (
              <RepoList
                repos={repos.data.repositories}
                selected={repository}
                onSelect={(r) => {
                  setRepository(r)
                  setConfirmPublic(false)
                }}
              />
            )}
          </div>

          {isPublic && (
            <div className="space-y-2 rounded-md border border-warning/40 bg-warning/10 px-3 py-2">
              <p className="text-xs text-warning">
                <span className="font-mono">{repository}</span> is public. Anyone can read this issue, including the error text below.
              </p>
              <label className="flex items-center gap-2 text-xs text-white/80 light:text-black/80">
                <Checkbox checked={confirmPublic} onCheckedChange={(v) => setConfirmPublic(v === true)} aria-label="Post to a public repository" />
                Post it to this public repository
              </label>
            </div>
          )}

          <div className="space-y-1.5">
            <div className="flex items-baseline justify-between">
              <Label htmlFor="github-issue-title" className="text-brand-main-200">
                Title
              </Label>
              <span className={cn('text-[10px]', titleLen > MAX_GITHUB_TITLE ? 'text-danger' : 'text-white/35 light:text-black/35')}>
                {titleLen}/{MAX_GITHUB_TITLE}
              </span>
            </div>
            <Input
              id="github-issue-title"
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              disabled={preview.isPending}
              className={evaluationInputClass}
            />
          </div>

          <div className="space-y-1.5">
            <div className="flex items-baseline justify-between">
              <Label htmlFor="github-issue-body" className="text-brand-main-200">
                Body
              </Label>
              {bodyBytes > MAX_GITHUB_BODY && <span className="text-[10px] text-danger">Too long for GitHub</span>}
            </div>
            {preview.isError ? (
              <p className="text-xs text-danger">Could not build the issue text. Close and try again.</p>
            ) : (
              <Textarea
                id="github-issue-body"
                value={body}
                onChange={(e) => setBody(e.target.value)}
                disabled={preview.isPending}
                rows={12}
                className={cn(evaluationTextareaClass, 'max-h-72 font-mono text-[11px] leading-relaxed')}
              />
            )}
            {!consoleLinkAvailable && (
              <p className="text-[10px] text-white/40 light:text-black/40">
                The body has no link back to Everstack: this gateway does not link to its console (on self-hosted, set
                server.config.console_url).
              </p>
            )}
          </div>

          <DialogFooter>
            <Button type="button" variant="ghost" disabled={create.isPending} onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" disabled={!ready || create.isPending}>
              {create.isPending ? 'Creating…' : 'Create issue'}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
