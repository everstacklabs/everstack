import { ListEmpty } from '@/components/layout/shell/list-empty'
import { MessageSquare } from 'lucide-react'
import { useState, type KeyboardEvent } from 'react'
import { Link } from '@tanstack/react-router'
import dayjs from 'dayjs'
import relativeTime from 'dayjs/plugin/relativeTime'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { cn } from '@everstack/utils/functions/cn'
import { timestampToMillis } from '@/components/observability/metrics/buckets'
import { ConfirmDialog } from '@/components/observability/metrics/dashboard-dialogs'
import { useAddIssueComment, useDeleteIssueComment, useUpdateIssueComment } from '@/hooks/observability/use-issues'
import { TimelineKind, type TimelineEntry } from '@everstack/proto/everstack/issues/v1/issues_pb'
import { githubRef, safeGitHubURL } from './github'
import { replayBlock } from '@/lib/replay-privacy'
import {
  MAX_COMMENT_LENGTH,
  commentLength,
  commentSendable,
  isDerived,
  deletedCommentText,
  isSendShortcut,
  timelineIcon,
  timelineText,
} from './timeline'

dayjs.extend(relativeTime)

const { Button, Textarea } = ui

const TEXTAREA =
  'min-h-9 resize-none text-[13px] leading-relaxed text-brand-main-50 placeholder:text-brand-main-450 [field-sizing:content] max-h-60'

const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform)
const SEND_HINT = isMac ? '⌘ Enter' : 'Ctrl Enter'
/** The same shortcut as keys, for the composer at rest. */
const SEND_KEYS = isMac ? '⌘↵' : 'Ctrl ↵'

const TIME = 'shrink-0 pt-px text-xs whitespace-nowrap text-brand-main-450'
const QUIET = 'text-xs text-brand-main-450 outline-none transition-colors hover:text-brand-main-50 focus-visible:text-brand-main-50'

function when(ms: number | null) {
  if (!ms || ms <= 0) return { rel: '', abs: undefined }
  // Under a minute either way (clock skew included) reads "just now".
  const rel = Math.abs(Date.now() - ms) < 60_000 ? 'just now' : dayjs(ms).fromNow()
  return { rel, abs: dayjs(ms).format('MMM D, YYYY HH:mm:ss') }
}

/** Remaining characters, shown only near the limit. */
function LengthHint({ body }: { body: string }) {
  const n = commentLength(body)
  if (n < MAX_COMMENT_LENGTH - 500) return null
  return (
    <span className={cn('font-mono text-[11px]', n > MAX_COMMENT_LENGTH ? 'text-danger' : 'text-brand-main-450')}>
      {n.toLocaleString('en-US')}/{MAX_COMMENT_LENGTH.toLocaleString('en-US')}
    </span>
  )
}

/**
 * Posts a comment. At rest it is one quiet line with the send shortcut; with
 * focus or a draft it opens into a text area with the hint and the button.
 * Cmd/Ctrl+Enter sends.
 */
function Composer({ fingerprint, canComment }: { fingerprint: string; canComment: boolean }) {
  const [body, setBody] = useState('')
  const [focused, setFocused] = useState(false)
  const add = useAddIssueComment()
  const sendable = commentSendable(body) && !add.isPending
  const send = () => {
    if (!sendable) return
    add.mutate({ fingerprint, body }, { onSuccess: () => setBody('') })
  }
  if (!canComment) {
    return <p className="mt-3 text-[13px] text-brand-main-450">Sign in to the console to comment.</p>
  }
  const open = focused || body !== ''
  return (
    <div
      className={cn(
        'mt-2.5 rounded-lg bg-[var(--es-control-bg)] transition-shadow',
        open ? 'shadow-[0_0_0_0.5px_var(--es-edge-strong)]' : 'shadow-[0_0_0_0.5px_var(--es-edge)]',
      )}
    >
      <div className="flex items-start">
        <textarea
          rows={1}
          value={body}
          onChange={(e) => setBody(e.target.value)}
          onFocus={() => setFocused(true)}
          onBlur={() => setFocused(false)}
          onKeyDown={(e: KeyboardEvent<HTMLTextAreaElement>) => {
            if (isSendShortcut(e)) {
              e.preventDefault()
              send()
            }
          }}
          placeholder="Leave a comment…"
          aria-label="Comment"
          className={cn(
            'block min-w-0 flex-1 resize-none bg-transparent py-[7px] pr-2 pl-3 text-[13px] leading-5 text-brand-main-50 outline-none placeholder:text-brand-main-400',
            open ? 'max-h-60 min-h-[68px] [field-sizing:content]' : 'h-[34px] overflow-hidden',
          )}
        />
        {!open && (
          <kbd
            aria-hidden
            className="mt-[8px] mr-2 shrink-0 rounded px-1.5 py-px font-mono text-[10.5px] text-brand-main-450 shadow-[0_0_0_0.5px_var(--es-edge-strong)]"
          >
            {SEND_KEYS}
          </kbd>
        )}
      </div>
      {open && (
        <div className="flex items-center justify-between gap-2 pr-1.5 pb-1.5 pl-3">
          <span className="text-xs text-brand-main-450">Plain text. {SEND_HINT} to send.</span>
          <div className="flex items-center gap-2">
            <LengthHint body={body} />
            <Button
              size="sm"
              className="h-7 px-3 text-xs"
              disabled={!sendable}
              // Keep the field's focus, so an empty draft does not fold away under the pointer.
              onMouseDown={(e) => e.preventDefault()}
              onClick={send}
            >
              {add.isPending ? 'Posting…' : 'Comment'}
            </Button>
          </div>
        </div>
      )}
    </div>
  )
}

function CommentEditor({ entry, onDone }: { entry: TimelineEntry; onDone: () => void }) {
  const [body, setBody] = useState(entry.body)
  const save = useUpdateIssueComment()
  const sendable = commentSendable(body) && body.trim() !== entry.body && !save.isPending
  const submit = () => {
    if (!sendable) return
    save.mutate({ id: entry.commentId, body }, { onSuccess: onDone })
  }
  return (
    <div className="mt-1.5 space-y-2">
      <Textarea
        autoFocus
        value={body}
        onChange={(e) => setBody(e.target.value)}
        onKeyDown={(e: KeyboardEvent<HTMLTextAreaElement>) => {
          if (isSendShortcut(e)) {
            e.preventDefault()
            submit()
          } else if (e.key === 'Escape') {
            e.preventDefault()
            onDone()
          }
        }}
        aria-label="Edit comment"
        className={TEXTAREA}
      />
      <div className="flex items-center justify-end gap-2">
        <LengthHint body={body} />
        <Button variant="outline" size="sm" className="h-7 px-2.5 text-xs" onClick={onDone} disabled={save.isPending}>
          Cancel
        </Button>
        <Button size="sm" className="h-7 px-2.5 text-xs" onClick={submit} disabled={!sendable}>
          {save.isPending ? 'Saving…' : 'Save'}
        </Button>
      </div>
    </div>
  )
}

function CommentEntry({ entry }: { entry: TimelineEntry }) {
  const [editing, setEditing] = useState(false)
  const [confirming, setConfirming] = useState(false)
  const del = useDeleteIssueComment()
  const at = when(timestampToMillis(entry.at))

  if (entry.deleted) {
    return (
      <>
        {/* The author or an admin may have deleted it, so say whose it was, not who removed it. */}
        <div className="min-w-0 text-brand-main-450">{deletedCommentText(entry.actorDisplay)}</div>
        <span className={TIME} title={at.abs}>
          {at.rel}
        </span>
      </>
    )
  }
  return (
    <>
      <div className="min-w-0">
        <div>
          <span className="font-medium text-brand-main-100">{entry.actorDisplay}</span> commented
          {entry.edited && <span className="text-brand-main-450"> (edited)</span>}
        </div>
        {editing ? (
          <CommentEditor entry={entry} onDone={() => setEditing(false)} />
        ) : (
          // Plain text: React escapes it, and pre-wrap keeps the line breaks.
          <div className="mt-1.5 leading-normal break-words whitespace-pre-wrap text-brand-main-100">{entry.body}</div>
        )}
        <ConfirmDialog
          open={confirming}
          onOpenChange={setConfirming}
          heading="Delete this comment?"
          body="The text is removed for good. The timeline keeps a note that a comment was deleted."
          confirmLabel="Delete"
          pendingLabel="Deleting…"
          pending={del.isPending}
          destructive
          onConfirm={() => del.mutate({ id: entry.commentId }, { onSettled: () => setConfirming(false) })}
        />
      </div>
      <span className="flex shrink-0 items-center gap-3">
        {!editing && entry.editable && (
          <>
            {entry.canEdit && (
              <button type="button" onClick={() => setEditing(true)} className={QUIET}>
                Edit
              </button>
            )}
            <button type="button" onClick={() => setConfirming(true)} className={cn(QUIET, 'hover:text-danger focus-visible:text-danger')}>
              Delete
            </button>
          </>
        )}
        <span className={TIME} title={at.abs}>
          {at.rel}
        </span>
      </span>
    </>
  )
}

/** The GitHub item a GitHub entry names, as owner/repo#12, opening on GitHub. */
function GitHubRefLink({ url }: { url: string }) {
  const href = safeGitHubURL(url)
  const label = githubRef(url)
  return (
    <>
      {' '}
      {href ? (
        <a
          {...replayBlock}
          href={href}
          target="_blank"
          rel="noopener noreferrer"
          className="font-mono text-xs text-brand-main-100 hover:text-brand-main-50 hover:underline"
        >
          {label}
        </a>
      ) : (
        <span className="font-mono text-xs text-brand-main-100">{label}</span>
      )}
    </>
  )
}

function EventEntry({ entry }: { entry: TimelineEntry }) {
  const at = when(timestampToMillis(entry.at))
  const derived = isDerived(entry)
  return (
    <>
      <div className="min-w-0">
        {derived ? (
          <span className={entry.kind === TimelineKind.REGRESSED ? 'text-warning' : undefined}>{timelineText(entry)}</span>
        ) : (
          <>
            <span className="font-medium text-brand-main-100">{entry.actorDisplay}</span> {timelineText(entry)}
            {entry.kind === TimelineKind.GITHUB && entry.url && <GitHubRefLink url={entry.url} />}
            {entry.kind === TimelineKind.ALERT && (
              <>
                {' '}
                <Link to="/observability/alerts" search={{ tab: 'history' }} className="text-brand-main-100 hover:text-brand-main-50 hover:underline">
                  View alerts
                </Link>
              </>
            )}
          </>
        )}
      </div>
      <span className={TIME} title={at.abs}>
        {at.rel}
      </span>
    </>
  )
}

/**
 * The issue's activity: status changes, assignments, labels, comments and
 * the derived first seen and regressed events, newest first, then the
 * comment composer.
 */
export function IssueTimeline({
  fingerprint,
  entries,
  hasMore,
  canComment,
}: {
  fingerprint: string
  entries: readonly TimelineEntry[]
  hasMore: boolean
  /** Commenting needs a signed-in user. */
  canComment: boolean
}) {
  return (
    <div>
      {entries.length > 0 && (
        <ol>
          {entries.map((e) => (
            <li key={e.id} className="grid grid-cols-[18px_minmax(0,1fr)_auto] items-start gap-x-3 py-1.5 text-[13px] leading-[18px] text-brand-main-200">
              <span className="grid size-[18px] place-items-center">
                <Iconify.Icon
                  icon={timelineIcon(e)}
                  className={cn('size-3.5', e.kind === TimelineKind.REGRESSED ? 'text-warning' : 'text-brand-main-400')}
                />
              </span>
              {e.kind === TimelineKind.COMMENT ? <CommentEntry entry={e} /> : <EventEntry entry={e} />}
            </li>
          ))}
        </ol>
      )}
      {!entries.some((e) => !isDerived(e)) && (
        <ListEmpty compact icon={MessageSquare} title="No activity">
          Comments and triage changes appear here.
        </ListEmpty>
      )}
      {hasMore && <p className="py-1.5 text-xs text-brand-main-450">Showing the latest 200 entries.</p>}
      <Composer fingerprint={fingerprint} canComment={canComment} />
    </div>
  )
}
