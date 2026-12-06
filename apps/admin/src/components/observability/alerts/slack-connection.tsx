import { useEffect, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Button } from '@everstack/ui/components'
import { getSlackDestinationAuthorization } from '@/server/alerts'
import { useOrganizationId } from '@/hooks/observability/use-alerts'

export type SlackGrant = { code: string; state: string }

export function SlackConnection({ grant, onChange }: { grant?: SlackGrant; onChange: (value?: SlackGrant) => void }) {
    const org = useOrganizationId()
    const availability = useQuery({
        queryKey: ['alert-slack-authorization', org],
        queryFn: () => getSlackDestinationAuthorization(false),
        enabled: !!org,
        retry: false,
    })
    const stop = useRef<(() => void) | null>(null)
    const [waiting, setWaiting] = useState(false)
    const [error, setError] = useState('')
    useEffect(() => () => stop.current?.(), [org])
    if (!availability.data?.available) return null

    async function connect() {
        const popup = window.open('about:blank', '_blank', 'popup,width=620,height=730')
        if (!popup) { setError('Allow the Slack window to open and try again.'); return }
        setError('')
        setWaiting(true)
        let active = true
        let state: string | null = null
        let callbackOrigin: string | undefined
        const finish = () => {
            active = false
            clearInterval(timer)
            window.removeEventListener('message', receive)
            popup?.close()
            stop.current = null
            setWaiting(false)
        }
        const receive = (event: MessageEvent) => {
            if (!popup || !state || !callbackOrigin || event.source !== popup || event.origin !== callbackOrigin) return
            if (event.data?.type === 'everstack.slack.ready') {
                popup.postMessage({ type: 'everstack.slack.challenge', state }, callbackOrigin)
            } else if (event.data?.type === 'everstack.slack.result' && event.data.state === state) {
                if (event.data.denied || !event.data.code) setError('Slack authorization was cancelled.')
                else onChange({ state, code: event.data.code })
                finish()
            }
        }
        const deadline = Date.now() + 10 * 60_000
        const timer = window.setInterval(() => {
            if (popup.closed || Date.now() > deadline) finish()
        }, 750)
        window.addEventListener('message', receive)
        stop.current = finish
        try {
            const response = await getSlackDestinationAuthorization(true)
            if (!active) return
            const auth = new URL(response.authorizationUrl)
            if (auth.origin !== 'https://slack.com' || auth.pathname !== '/oauth/v2/authorize') throw new Error()
            state = auth.searchParams.get('state')
            callbackOrigin = new URL(auth.searchParams.get('redirect_uri') ?? '').origin
            if (!state) throw new Error()
            popup.location.replace(auth.href)
        } catch {
            if (active) { setError('Could not start Slack authorization.'); finish() }
        }
    }

    return <div className="space-y-2">
        {grant ? <div className="flex items-center justify-between rounded-md border border-brand-main-600 px-3 py-2 text-sm">
            Slack channel authorized
            <Button type="button" variant="ghost" size="sm" onClick={() => onChange(undefined)}>Change</Button>
        </div> : <Button type="button" variant="outline" disabled={waiting} onClick={connect}>{waiting ? 'Waiting for Slack…' : 'Add to Slack'}</Button>}
        {error && <p role="alert" className="text-xs text-danger">{error}</p>}
    </div>
}
