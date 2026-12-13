import { Clock } from 'lucide-react'
import { ui } from '@everstack/ui'
import { Route } from '@/routes/deployments/studio/$workflowId'
import { VersionList } from './version-list'

const { Sheet, SheetContent, SheetHeader, SheetTitle, SheetDescription } = ui

interface VersionHistorySheetProps {
    open: boolean
    onOpenChange: (open: boolean) => void
}

export function VersionHistorySheet({ open, onOpenChange }: VersionHistorySheetProps) {
    const navigate = Route.useNavigate()
    return <Sheet open={open} onOpenChange={onOpenChange}>
        <SheetContent overlayClassName="bg-transparent" className="flex w-full flex-col sm:max-w-sm">
            <SheetHeader>
                <SheetTitle className="flex items-center gap-2 text-sm font-medium text-brand-main-50">
                    <Clock aria-hidden className="size-4 text-brand-main-400" />Version history
                </SheetTitle>
                <SheetDescription className="sr-only">Review published versions and restore a version to your draft.</SheetDescription>
            </SheetHeader>
            {open && <VersionList onSelect={(version) => {
                onOpenChange(false)
                void navigate({ search: (prev) => ({ ...prev, version }) })
            }} />}
        </SheetContent>
    </Sheet>
}
