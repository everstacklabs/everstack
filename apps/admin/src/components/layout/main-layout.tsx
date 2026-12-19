import { useState, type PropsWithChildren } from 'react'
import { AuthLoadingScreen } from './auth-layout'
import { ConsoleShell } from './shell/console-shell'
import { useOnboardingSync } from '@/hooks/use-onboarding-sync'
import { useRouterState } from '@tanstack/react-router'
import { HostingWrites, useHostingIdentity, useHostingRolloutFlags } from '@/hooks/use-hosting-capabilities'
import { DeploymentsAnswered, DeploymentsNav, DeploymentsPages, DeploymentsPersonal, DeploymentsSettled, HostingRedesign } from '@/lib/hosting-redesign'
import { isReplayReadableRoute, replayMask } from '@/lib/replay-privacy'

type MainLayoutProps = PropsWithChildren<{}>

export function MainLayout({ children }: MainLayoutProps) {
    // Hydrate onboarding state from the server and persist changes back. Mounted
    // here, once, inside the authenticated shell so the session is established
    // before the GET fires.
    useOnboardingSync()
    // Session replay masks page content by default; see replay-privacy.ts.
    const pathname = useRouterState({ select: (s) => s.location.pathname })
    const identity = useHostingIdentity()
    const [writes, setWrites] = useState(0)
    const rollout = useHostingRolloutFlags(identity, writes > 0)
    // Keep the session screen only for the org handoff. Mounting pages
    // before the transport switches would issue reads under the old org.
    if (!identity) return <AuthLoadingScreen />
    const mask = isReplayReadableRoute(pathname) ? {} : replayMask

    return (
        <HostingRedesign value={rollout.redesign}>
            <DeploymentsNav value={rollout.deployments}>
                <DeploymentsPages value={rollout.pages}>
                    <DeploymentsPersonal value={rollout.personal}>
                        <DeploymentsSettled value={rollout.settled}>
                            <DeploymentsAnswered value={rollout.answered}>
                                <HostingWrites value={setWrites}>
                                    <ConsoleShell>
                                        <main {...mask} className="flex-1 min-h-0 flex flex-col overflow-y-auto scrollbar-macos">
                                            {children}
                                        </main>
                                    </ConsoleShell>
                                </HostingWrites>
                            </DeploymentsAnswered>
                        </DeploymentsSettled>
                    </DeploymentsPersonal>
                </DeploymentsPages>
            </DeploymentsNav>
        </HostingRedesign>
    )
}
