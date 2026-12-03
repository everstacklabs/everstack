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
  'min-h-16 resize-y border-brand-main-600 bg-brand-main-900/60 text-xs leading-relaxed text-white placeholder:text-white/35 focus-visible:border-brand-secondary-500 focus-visible:ring-[1px] focus-visible:ring-brand-secondary-500/40 light:bg-white light:text-brand-main-50 light:placeholder:text-black/35'

const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform)
const SEND_HINT = isMac ? '⌘ Enter' : 'Ctrl Enter'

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
    <span className={cn('font-mono text-[10px]', n > MAX_COMMENT_LENGTH ? 'text-danger' : 'text-white/40 light:text-black/40')}>
      {n.toLocaleString('en-US')}/{MAX_COMMENT_LENGTH.toLocaleString('en-US')}
    </span>
  )
}

/** Posts a comment. Cmd/Ctrl+Enter sends. */
function Composer({ fingerprint, canComment }: { fingerprint: string; canComment: boolean }) {
  const [body, setBody] = useState('')
  const add = useAddIssueComment()
  const sendable = commentSendable(body) && !add.isPending
  const send = () => {
    if (!sendable) return
    add.mutate({ fingerprint, body }, { onSuccess: () => setBody('') })
  }
  if (!canComment) {
    return (
      <div className="rounded border border-brand-main-800 px-2.5 py-2 text-[11px] text-white/40 light:text-black/40">
        Sign in to the console to comment.
      </div>
    )
  }
  return (
    <div className="space-y-1.5">
      <Textarea
        value={body}
        onChange={(e) => setBody(e.target.value)}
        onKeyDown={(e: KeyboardEvent<HTMLTextAreaElement>) => {
          if (isSendShortcut(e)) {
            e.preventDefault()
            send()
          }
        }}
        placeholder="Leave a comment"
        aria-label="Comment"
        className={TEXTAREA}
      />
      <div className="flex items-center justify-between gap-2">
        <span className="text-[10px] text-white/30 light:text-black/30">Plain text. {SEND_HINT} to send.</span>
        <div className="flex items-center gap-2">
          <LengthHint body={body} />
          <Button size="sm" className="h-7 px-3 text-xs" disabled={!sendable} onClick={send}>
            {add.isPending ? 'Posting…' : 'Comment'}
          </Button>
        </div>
      </div>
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
    <div className="mt-1 space-y-1.5">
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
        <Button variant="ghost" size="sm" className="h-6 px-2 text-[11px]" onClick={onDone} disabled={save.isPending}>
          Cancel
        </Button>
        <Button size="sm" className="h-6 px-2.5 text-[11px]" onClick={submit} disabled={!sendable}>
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
      <div className="min-w-0 text-[11px] text-white/35 light:text-black/35">
        {/* The author or an admin may have deleted it, so say whose it was, not who removed it. */}
        <span className="italic">{deletedCommentText(entry.actorDisplay)}</span>
        <div className="text-[10px] not-italic text-white/30 light:text-black/30" title={at.abs}>
          {at.rel}
        </div>
      </div>
    )
  }
  return (
    <div className="min-w-0 flex-1">
      <div className="flex items-center gap-2 text-[11px]">
        <span className="truncate font-medium text-white/80 light:text-black/80">{entry.actorDisplay}</span>
        <span className="shrink-0 text-[10px] text-white/30 light:text-black/30" title={at.abs}>
          {at.rel}
          {entry.edited && ' (edited)'}
        </span>
        {!editing && entry.editable && (
          <span className="ml-auto flex shrink-0 items-center gap-2 text-[10px]">
            {entry.canEdit && (
              <button
                type="button"
                onClick={() => setEditing(true)}
                className="text-white/40 hover:text-white/80 light:text-black/40 light:hover:text-black/80"
              >
                Edit
              </button>
            )}
            <button
              type="button"
              onClick={() => setConfirming(true)}
              className="text-white/40 hover:text-danger light:text-black/40"
            >
              Delete
            </button>
          </span>
        )}
      </div>
      {editing ? (
        <CommentEditor entry={entry} onDone={() => setEditing(false)} />
      ) : (
        // Plain text: React escapes it, and pre-wrap keeps the line breaks.
        <div className="mt-1 whitespace-pre-wrap break-words rounded border border-brand-main-800 bg-brand-main-900/60 px-2.5 py-1.5 text-xs leading-relaxed text-white/80 light:text-black/80">
          {entry.body}
        </div>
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
          className="font-mono text-white/70 hover:text-white hover:underline light:text-black/70 light:hover:text-black"
        >
          {label}
        </a>
      ) : (
        <span className="font-mono text-white/70 light:text-black/70">{label}</span>
      )}
    </>
  )
}

function EventEntry({ entry }: { entry: TimelineEntry }) {
  const at = when(timestampToMillis(entry.at))
  const derived = isDerived(entry)
  return (
    <div className="min-w-0 text-[11px]">
      {derived ? (
        <span className={entry.kind === TimelineKind.REGRESSED ? 'text-warning' : 'text-white/60 light:text-black/60'}>
          {timelineText(entry)}
        </span>
      ) : (
        <>
          <span className="text-white/75 light:text-black/75">{entry.actorDisplay}</span>{' '}
          <span className="text-white/50 light:text-black/50">{timelineText(entry)}</span>
          {entry.kind === TimelineKind.GITHUB && entry.url && <GitHubRefLink url={entry.url} />}
          {entry.kind === TimelineKind.ALERT && (
            <>
              {' '}
              <Link
                to="/observability/alerts"
                search={{ tab: 'history' }}
                className="text-white/70 hover:text-white hover:underline light:text-black/70 light:hover:text-black"
              >
                View alerts
              </Link>
            </>
          )}
        </>
      )}
      <div className="text-[10px] text-white/30 light:text-black/30" title={at.abs}>
        {at.rel}
      </div>
    </div>
  )
}

/**
 * The issue's timeline: a comment composer, then status changes,
 * assignments, labels, comments and the derived first seen and regressed
 * events, newest first.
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
    <div className="space-y-3">
      <Composer fingerprint={fingerprint} canComment={canComment} />
      {!entries.some((e) => !isDerived(e)) && (
        <div className="text-[11px] text-white/35 light:text-black/35">No comments or triage changes yet.</div>
      )}
      {entries.length > 0 && (
        <ol className="space-y-3">
          {entries.map((e) => {
            const comment = e.kind === TimelineKind.COMMENT
            return (
              <li key={e.id} className="flex items-start gap-2">
                <Iconify.Icon
                  icon={timelineIcon(e)}
                  className={cn(
                    'mt-0.5 size-3 shrink-0',
                    e.kind === TimelineKind.REGRESSED ? 'text-warning' : 'text-white/40 light:text-black/40',
                  )}
                />
                {comment ? <CommentEntry entry={e} /> : <EventEntry entry={e} />}
              </li>
            )
          })}
        </ol>
      )}
      {hasMore && (
        <div className="text-[10px] text-white/30 light:text-black/30">Showing the latest 200 entries.</div>
      )}
    </div>
  )
}
