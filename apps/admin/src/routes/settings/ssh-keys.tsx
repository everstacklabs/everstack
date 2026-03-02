import { createFileRoute } from '@tanstack/react-router'
import { SSHKeysSection } from '@/components/settings/profile/ssh-keys-section'

export const Route = createFileRoute('/settings/ssh-keys')({
    component: RouteComponent,
})

function RouteComponent() {
    return (
        <div className="space-y-4 p-8 px-60 mx-auto w-full overflow-y-auto">
            <SSHKeysSection />
        </div>
    )
}
