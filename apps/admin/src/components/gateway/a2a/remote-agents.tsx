import { useState } from 'react'
import { ui } from '@everstack/ui'
import { useRemoteAgents, useUpsertRemoteAgent, useDeleteRemoteAgent } from '@/hooks/gateway/use-interop'

const { Button, Dialog, DialogContent, DialogTitle, DialogDescription, Input, Label } = ui

/** Registry of external A2A agents the tenant's agents can call by name via the
 *  call_external_agent tool. */
export function RemoteAgents() {
    const { data: remotes } = useRemoteAgents()
    const upsert = useUpsertRemoteAgent()
    const del = useDeleteRemoteAgent()

    const [open, setOpen] = useState(false)
    const [name, setName] = useState('')
    const [endpoint, setEndpoint] = useState('')
    const [token, setToken] = useState('')

    const reset = () => {
        setName('')
        setEndpoint('')
        setToken('')
    }

    const save = () => {
        if (!name.trim() || !endpoint.trim()) return
        upsert.mutate(
            { name: name.trim(), endpoint: endpoint.trim(), auth_token: token || undefined },
            {
                onSuccess: () => {
                    setOpen(false)
                    reset()
                },
            },
        )
    }

    const list = remotes ?? []

}
