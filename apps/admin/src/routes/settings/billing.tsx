import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { Zap } from 'lucide-react'
import { Button } from '@everstack/ui/components'
import { ListEmpty } from '@/components/layout/shell/list-empty'

export const Route = createFileRoute('/settings/billing')({
    component: CommunityEditionBillingPage,
    // Accept existing bookmarks and links from the usage page.
    validateSearch: (search: Record<string, unknown>) => ({
        upgrade_success: search.upgrade_success === 'true' || search.upgrade_success === true,
        plan: search.plan as string | undefined,
        ...(search.downgrade === 'pending' ? { downgrade: 'pending' } : {}),
    }),
})

function CommunityEditionBillingPage() {
    const navigate = useNavigate()
    return (
        <div className="flex flex-1 flex-col items-center justify-center">
            <ListEmpty
                icon={Zap}
                title="Community Edition"
                action={
                    <Button onClick={() => void navigate({ to: '/vault/api-keys' })}>
                        Manage API keys
                    </Button>
                }
            >
                Your providers bill you directly. Set spending limits on individual API keys in the vault.
            </ListEmpty>
        </div>
    )
}
