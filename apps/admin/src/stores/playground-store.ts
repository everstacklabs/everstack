import { create } from 'zustand'
import { persist } from 'zustand/middleware'

export type PlaygroundRole = 'system' | 'user' | 'assistant'

export type ComposerMessage = {
    id: string
    role: PlaygroundRole
    text: string
}

export type PlaygroundVariant = {
    id: string
    model: string
    temperature: number
    maxTokens?: number
    topP?: number
}

const newId = () =>
    typeof crypto !== 'undefined' && 'randomUUID' in crypto
        ? crypto.randomUUID()
        : `${Date.now()}-${Math.random().toString(36).slice(2)}`

const defaultMessages = (): ComposerMessage[] => [
    { id: newId(), role: 'system', text: '' },
    { id: newId(), role: 'user', text: '' },
]

const defaultVariant = (): PlaygroundVariant => ({
    id: newId(),
    model: '',
    temperature: 0.7,
})

export const MAX_VARIANTS = 4

interface PlaygroundStore {
    messages: ComposerMessage[]
    variants: PlaygroundVariant[]

    addMessage: () => void
    removeMessage: (id: string) => void
    setMessageText: (id: string, text: string) => void
    setMessageRole: (id: string, role: PlaygroundRole) => void

    addVariant: () => void
    removeVariant: (id: string) => void
    updateVariant: (id: string, patch: Partial<Omit<PlaygroundVariant, 'id'>>) => void

    /** Replace composer state wholesale (URL prefill, prompt load, trace re-run). */
    loadConversation: (input: {
        messages: Array<{ role: PlaygroundRole; text: string }>
        model?: string
        temperature?: number
    }) => void
    resetConversation: () => void
}

export const usePlaygroundStore = create<PlaygroundStore>()(
    persist(
        (set) => ({
            messages: defaultMessages(),
            variants: [defaultVariant()],

            addMessage: () =>
                set((s) => {
                    // Alternate role from the last non-system message so a
                    // conversation reads user / assistant / user out of the box.
                    const last = [...s.messages].reverse().find((m) => m.role !== 'system')
                    const role: PlaygroundRole = last?.role === 'user' ? 'assistant' : 'user'
                    return { messages: [...s.messages, { id: newId(), role, text: '' }] }
                }),
            removeMessage: (id) =>
                set((s) => ({
                    messages:
                        s.messages.length > 1
                            ? s.messages.filter((m) => m.id !== id)
                            : s.messages,
                })),
            setMessageText: (id, text) =>
                set((s) => ({
                    messages: s.messages.map((m) => (m.id === id ? { ...m, text } : m)),
                })),
            setMessageRole: (id, role) =>
                set((s) => ({
                    messages: s.messages.map((m) => (m.id === id ? { ...m, role } : m)),
                })),

            addVariant: () =>
                set((s) => {
                    if (s.variants.length >= MAX_VARIANTS) return s
                    // Seed the new column from the last one so comparing two
                    // models starts from identical params.
                    const seed = s.variants[s.variants.length - 1]
                    return {
                        variants: [
                            ...s.variants,
                            { ...(seed ?? defaultVariant()), id: newId(), model: '' },
                        ],
                    }
                }),
            removeVariant: (id) =>
                set((s) => ({
                    variants:
                        s.variants.length > 1
                            ? s.variants.filter((v) => v.id !== id)
                            : s.variants,
                })),
            updateVariant: (id, patch) =>
                set((s) => ({
                    variants: s.variants.map((v) => (v.id === id ? { ...v, ...patch } : v)),
                })),

            loadConversation: ({ messages, model, temperature }) =>
                set((s) => ({
                    messages: messages.length
                        ? messages.map((m) => ({ id: newId(), ...m }))
                        : defaultMessages(),
                    variants: s.variants.map((v, i) =>
                        i === 0
                            ? {
                                  ...v,
                                  ...(model !== undefined ? { model } : {}),
                                  ...(temperature !== undefined ? { temperature } : {}),
                              }
                            : v,
                    ),
                })),
            resetConversation: () =>
                set(() => ({ messages: defaultMessages() })),
        }),
        {
            name: 'playground-composer',
        },
    ),
)
