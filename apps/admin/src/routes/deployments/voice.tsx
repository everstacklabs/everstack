import { createFileRoute } from '@tanstack/react-router'
import { VoiceProfilesList } from '@/components/deployments/voice/voice-profiles-list'

export const Route = createFileRoute('/deployments/voice')({
    component: VoicePage,
})

function VoicePage() {
    return <VoiceProfilesList />
}
