import { create } from 'zustand'
import { persist } from 'zustand/middleware'

interface OnboardingStore {
    dismissed: boolean
    minimized: boolean
    celebrationShown: boolean

    dismiss: () => void
    toggleMinimized: () => void
    markCelebrationShown: () => void
}

export const useOnboardingStore = create<OnboardingStore>()(
    persist(
        (set) => ({
            dismissed: false,
            minimized: false,
            celebrationShown: false,

            dismiss: () => set({ dismissed: true }),
            toggleMinimized: () => set((s) => ({ minimized: !s.minimized })),
            markCelebrationShown: () => set({ celebrationShown: true }),
        }),
        { name: 'evs:onboarding' },
    ),
)
