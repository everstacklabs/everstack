import { useState } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import { SSHKeysSection } from '@/components/settings/profile/ssh-keys-section'
import { AddSSHKeyDialog } from '@/components/settings/profile/add-ssh-key-dialog'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PrimaryAction } from '@/components/layout/shell/toolbar-controls'

export const Route = createFileRoute('/settings/ssh-keys')({
    component: RouteComponent,
})

function RouteComponent() {
    const gate = useFeatureGate(FeatureKey.SANDBOX_SSH)

    if (gate.isBlocked) {
        return (
            <FeatureGateBanner
                featureName="SSH Keys"
                description="SSH access to running sandboxes for debugging and development."
                requiredTier="Pro"
                upgradeUrl={gate.upgradeUrl}
                isCE={gate.isCE}
            />
        )
    }

    return <SSHKeysPage />
}

function SSHKeysPage() {
    const [adding, setAdding] = useState(false)
    const add = () => setAdding(true)

    return (
        <div className="flex h-full w-full flex-col">
            <PageToolbar>
                <span className="ml-auto" />
                <PrimaryAction label="Add SSH key" className="h-7" onClick={add} />
            </PageToolbar>
            <div className="min-h-0 flex-1 overflow-y-auto">
                <SSHKeysSection onAdd={add} />
            </div>
            <AddSSHKeyDialog open={adding} onOpenChange={setAdding} />
        </div>
    )
}
