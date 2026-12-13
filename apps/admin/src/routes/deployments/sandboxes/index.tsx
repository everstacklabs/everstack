import { LIST_BUCKETS } from '@/components/deployments/sandbox/sandbox-model'
import { createFileRoute, Link, redirect } from '@tanstack/react-router'
import { ArrowLeft, BookOpen, ChartNoAxesColumn } from 'lucide-react'
import { useMediaQuery } from '@everstack/ui'
import { z } from 'zod'
import { SnapshotsTab, VolumesTab } from '@/components/deployments/sandbox'
import { EmptyStart } from '@/components/deployments/sandbox/empty-start'
import { SandboxesList } from '@/components/deployments/sandbox/sandboxes-list'
import { SandboxUsageTab } from '@/components/deployments/sandbox/usage-tab'
import { useSandboxBilled } from '@/components/deployments/sandbox/use-sandbox-billed'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import {
    OverflowMenu,
    PrimaryAction,
    QUIET_BUTTON,
    ToolbarDivider,
    ToolbarSearch,
} from '@/components/layout/shell/toolbar-controls'
import { usePermissions } from '@/hooks/auth/use-permissions'

const SANDBOX_DOCS_URL = 'https://docs.everstack.ai/getting-started/sandboxes/overview/'

// The list is the page. Search and the group a footer count narrowed it to
// live in the URL, so a filtered list can be linked and survives Back.
// Snapshots and volumes are account-wide catalogues reached from "...".
//
// `tab` is the old five-tab page's parameter. Links to it still arrive (saved
// bookmarks, older emails), so it is accepted and redirected, never rendered.
const sandboxSearchSchema = z.object({
    q: z.string().optional().catch(undefined),
    show: z.enum(LIST_BUCKETS).optional().catch(undefined),
    view: z.enum(['snapshots', 'volumes', 'usage']).optional().catch(undefined),
    tab: z.string().optional().catch(undefined),
})

export const Route = createFileRoute('/deployments/sandboxes/')({
    component: SandboxPage,
    validateSearch: sandboxSearchSchema,
    beforeLoad: ({ search }) => {
        if (search.tab === undefined) return
        const view = search.tab === 'snapshots' || search.tab === 'volumes' ? search.tab : undefined
        throw redirect({ to: '/deployments/sandboxes', search: { view }, replace: true })
    },
})

function SandboxPage() {
    const { q = '', show, view } = Route.useSearch()
    const navigate = Route.useNavigate()
    const { can } = usePermissions()

    const billed = useSandboxBilled()
    const { isMobile } = useMediaQuery()

    if (view && (view !== 'usage' || billed)) {
        return (
            <div className="flex h-full w-full flex-col">
                <PageTabsTrailing>
                    <Link to="/deployments/sandboxes" className={QUIET_BUTTON}>
                        <ArrowLeft aria-hidden className="size-3.5" />
                        <span className="max-[380px]:sr-only">All sandboxes</span>
                    </Link>
                </PageTabsTrailing>
                <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
                    {view === 'usage' ? <SandboxUsageTab /> : view === 'snapshots' ? <SnapshotsTab /> : <VolumesTab />}
                </div>
            </div>
        )
    }

    return (
        <div className="flex h-full w-full flex-col">
                <PageTabsTrailing>
                    <ToolbarSearch
                        compact
                        value={q}
                        onChange={(value) =>
                            void navigate({ search: (prev) => ({ ...prev, q: value || undefined }), replace: true })
                        }
                        placeholder="Search sandboxes"
                        label="Search sandboxes"
                    />
                    {!isMobile && <ToolbarDivider />}
                    {billed && !isMobile && (
                        <Link to="/deployments/sandboxes" search={{ view: 'usage' }} aria-label="Sandbox usage" className={QUIET_BUTTON}>
                            <ChartNoAxesColumn aria-hidden className="size-3.5" />
                            <span className="max-lg:sr-only">Usage</span>
                        </Link>
                    )}
                    <a href={SANDBOX_DOCS_URL} target="_blank" rel="noreferrer" className={`${QUIET_BUTTON} max-md:hidden`}>
                        <BookOpen aria-hidden className="size-3.5" />
                        Docs
                    </a>

                    <OverflowMenu
                        label="More"
                        actions={[
                            ...(billed && isMobile ? [{
                                key: 'usage',
                                label: 'Sandbox usage',
                                icon: <ChartNoAxesColumn aria-hidden />,
                                onSelect: () => void navigate({ search: { view: 'usage' } }),
                            }] : []),
                            {
                                key: 'snapshots',
                                label: 'Snapshots',
                                onSelect: () => void navigate({ search: { view: 'snapshots' } }),
                            },
                            {
                                key: 'volumes',
                                label: 'Volumes',
                                onSelect: () => void navigate({ search: { view: 'volumes' } }),
                            },
                        ]}
                    />
                    {can('resource:create') && (
                        <PrimaryAction compact
                            className="h-7 text-[13px]"
                            label="New sandbox"
                            onClick={() => void navigate({ to: '/deployments/sandboxes/new' })}
                        />
                    )}
                </PageTabsTrailing>
            <SandboxesList
                query={q}
                show={show}
                onShow={(next) => void navigate({ search: (prev) => ({ ...prev, show: next }), replace: true })}
                onClearQuery={() => void navigate({ search: (prev) => ({ ...prev, q: undefined }), replace: true })}
                empty={<EmptyStart empty />}
            />
        </div>
    )
}
