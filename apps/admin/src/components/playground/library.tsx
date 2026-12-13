import { ListEmpty } from '@/components/layout/shell/list-empty'
import { useMemo, useState } from 'react'
import { useNavigate } from '@tanstack/react-router'
import {
  usePlaygrounds,
  useCreatePlayground,
  useDeletePlayground,
} from '@/hooks/evaluations/use-playgrounds'
import { Button, Loader, toast } from '@everstack/ui/components'
import { formatTimestamp } from '@everstack/utils/functions/index'
import { FolderOpen, BookOpen, Copy, Search, Trash2 } from 'lucide-react'
import { ui } from '@everstack/ui'
import type { Playground, PlaygroundConfig } from '@/server/playgrounds'
import {
  evaluationSheetBodyClass,
  evaluationSheetContentClass,
} from '@/components/evaluations/evaluation-form'
import { fieldHint } from '@/components/evaluations/definition-fields'

const {
  Input,
  Sheet,
  SheetContent,
  SheetHeader,
  SheetBody,
  SheetTitle,
  SheetDescription,
  SheetTrigger,
} = ui

export function Library({ current }: { current?: string }) {
  const [show, setShow] = useState(false)
  return (
    <Sheet open={show} onOpenChange={setShow}>
      <SheetTrigger asChild>
        <Button variant="transparent" size="sm">
          <FolderOpen className="size-4" />
          Saved
        </Button>
      </SheetTrigger>
      <SheetContent
        side="right"
        className={`${evaluationSheetContentClass} sm:max-w-lg`}
      >
        <SheetHeader>
          <SheetTitle>Saved playgrounds</SheetTitle>
          <SheetDescription className="sr-only">
            Open a saved setup to edit its prompts, models and test cases.
          </SheetDescription>
        </SheetHeader>
        <SheetBody className={evaluationSheetBodyClass}>
          <p className={fieldHint}>
            Open a setup to edit its prompts, models and test cases. Chat
            replies stay in the current session.
          </p>
          <LibraryList current={current} close={() => setShow(false)} />
        </SheetBody>
      </SheetContent>
    </Sheet>
  )
}

function LibraryList({
  current,
  close,
}: {
  current?: string
  close: () => void
}) {
  const navigate = useNavigate()
  const { data: playgrounds, isLoading, isError, refetch } = usePlaygrounds()
  const createMutation = useCreatePlayground()
  const archive = useDeletePlayground()
  const [search, setSearch] = useState('')
  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase()
    return (playgrounds ?? [])
      .filter((p) => p.name.toLowerCase().includes(q))
      .sort(
        (a, b) =>
          Number(b.updatedAt?.seconds ?? 0n) -
          Number(a.updatedAt?.seconds ?? 0n),
      )
  }, [playgrounds, search])

  const open = (id: string) => {
    close()
    return navigate({ to: '/evaluations/playground', search: { id } })
  }
  const create = async (name: string, config: PlaygroundConfig) => {
    try {
      const pg = await createMutation.mutateAsync({ name, config })
      if (pg?.id) void open(pg.id)
      else toast.error('Failed to create playground')
    } catch {
      toast.error('Failed to create playground')
    }
  }
  const remove = async (p: Playground) => {
    if (
      !window.confirm(
        'Archive “' + p.name + '”? It will be removed from the library.',
      )
    )
      return
    try {
      if (!(await archive.mutateAsync(p.id))) throw new Error()
      toast.success('Playground archived')
    } catch {
      toast.error('Could not archive playground')
    }
  }

  return (
    <section>
      <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
        <Button
          variant="outline"
          size="sm"
          disabled={createMutation.isPending}
          onClick={() => void create('Untitled playground', {})}
        >
          New playground
        </Button>
        <div className="relative w-full @lg:w-64">
          <Search className="pointer-events-none absolute left-2.5 top-2.5 size-3.5 text-brand-main-200" />
          <Input
            type="search"
            aria-label="Search playgrounds"
            placeholder="Search playgrounds"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            className="h-8 border-brand-main-600 bg-brand-main-900 pl-8 text-xs"
          />
        </div>
      </div>
      <div className="divide-y divide-brand-main-700 overflow-hidden rounded-lg border border-brand-main-600">
        {isLoading ? (
          <Loader loaderText="Loading playgrounds…" />
        ) : isError ? (
          <div role="alert" className="p-5 text-sm">
            Couldn’t load playgrounds.{' '}
            <Button variant="outline" size="xs" onClick={() => void refetch()}>
              Retry
            </Button>
          </div>
        ) : !filtered.length ? (
          <ListEmpty
            compact
            icon={BookOpen}
            title={search ? 'No matching playgrounds' : 'No saved playgrounds'}
            action={
              search && (
                <button
                  className="text-sm text-brand-main-100 underline underline-offset-4"
                  onClick={() => setSearch('')}
                >
                  Clear search
                </button>
              )
            }
          >
            {!search && 'Save this setup to use it again.'}
          </ListEmpty>
        ) : (
          filtered.map((p) => {
            const tasks = Array.isArray(p.config?.variants)
              ? p.config.variants.length || 1
              : 1
            const rows = Array.isArray(p.config?.rows)
              ? p.config.rows.length
              : 0
            return (
              <div
                key={p.id}
                className="flex items-center gap-1 pr-2 hover:bg-brand-main-900"
              >
                <button
                  className="flex min-w-0 flex-1 flex-wrap items-center gap-2 px-4 py-3 text-left"
                  onClick={() => void open(p.id)}
                >
                  <div className="min-w-0 flex-1 basis-44">
                    <div className="truncate text-sm font-medium">
                      {p.name || 'Untitled playground'}
                    </div>
                    <div className="mt-1 truncate text-xs text-brand-main-200">
                      {tasks} {tasks === 1 ? 'task' : 'tasks'} ·{' '}
                      {rows ? rows + (rows === 1 ? ' row' : ' rows') : 'Chat'}
                      {p.createdBy && ' · ' + p.createdBy}
                    </div>
                  </div>
                  <span className="text-xs text-brand-main-100">
                    {p.updatedAt && formatTimestamp(p.updatedAt)}
                  </span>
                </button>
                <Button
                  size="icon"
                  variant="transparent"
                  aria-label="Duplicate playground"
                  title="Duplicate"
                  disabled={createMutation.isPending}
                  onClick={() =>
                    void create(p.name + ' (copy)', p.config ?? {})
                  }
                >
                  <Copy className="size-3.5" />
                </Button>
                <Button
                  size="icon"
                  variant="transparent"
                  aria-label="Archive playground"
                  title={
                    current === p.id
                      ? 'Close this playground before archiving'
                      : 'Archive'
                  }
                  disabled={archive.isPending || current === p.id}
                  onClick={() => void remove(p)}
                >
                  <Trash2 className="size-3.5" />
                </Button>
              </div>
            )
          })
        )}
      </div>
    </section>
  )
}
