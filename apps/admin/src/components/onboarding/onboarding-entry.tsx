// What Home shows while onboarding is open: the map when the
// `onboarding_map` flag is on (the default), the launch center when it is
// off. The map is its own chunk, so the fallback costs it nothing.
import { lazy, Suspense } from 'react'
import { Loader2 } from 'lucide-react'
import { isOnboardingMapEnabled } from '@/lib/onboarding-map/flag'
import { LaunchCenter } from './launch-center'

const OnboardingMap = lazy(() => import('./map/onboarding-map'))

export function OnboardingEntry() {
  if (!isOnboardingMapEnabled()) return <LaunchCenter />
  return (
    <Suspense
      fallback={
        <div className="flex h-full items-center justify-center">
          <Loader2 className="size-5 animate-spin text-brand-main-400" />
        </div>
      }
    >
      <OnboardingMap />
    </Suspense>
  )
}
