import { createFileRoute } from '@tanstack/react-router'
import { SSHKeysSection } from '@/components/settings/profile/ssh-keys-section'

export const Route = createFileRoute('/settings/ssh-keys')({
    component: RouteComponent,
})

function RouteComponent() {
    return (
        <div className="p-6 space-y-8 max-w-4xl">
            <SSHKeysSection />
        </div>
    )
}
