import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import { VoiceProfilesList } from '@/components/deployments/voice/voice-profiles-list'

// Search lives in the URL, so a filtered list can be linked and survives
// Back; search and New voice profile sit in the tab row.
const voiceSearchSchema = z.object({
    search: z.string().optional().catch(undefined),
})

export const Route = createFileRoute('/deployments/voice')({
    component: VoicePage,
    validateSearch: voiceSearchSchema,
})

function VoicePage() {
    const gate = useFeatureGate(FeatureKey.VOICE)
    const { search = '' } = Route.useSearch()
    const navigate = Route.useNavigate()
    const setQuery = (value: string) =>
        void navigate({ search: (prev) => ({ ...prev, search: value || undefined }), replace: true })

    if (gate.isBlocked) {
        return (
            <FeatureGateBanner
                featureName="Voice"
                description="Voice cloning, text-to-speech, and speech-to-text capabilities for your agents and workflows."
                requiredTier="Pro"
                upgradeUrl={gate.upgradeUrl}
                isCE={gate.isCE}
            />
        )
    }

    // The toolbar (search, New voice profile) lives in the list, so it only
    // shows once the gate lets the page through.
    return <VoiceProfilesList query={search} onQueryChange={setQuery} />
}
