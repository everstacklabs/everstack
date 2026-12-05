// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, expect, it, vi } from 'vitest'
import { SlackConnection } from './slack-connection'

const authorize = vi.hoisted(() => vi.fn())
vi.mock('@/server/alerts', () => ({ getSlackDestinationAuthorization: authorize }))
vi.mock('@/hooks/observability/use-alerts', () => ({ useOrganizationId: () => 'org' }))
afterEach(() => { cleanup(); vi.unstubAllGlobals() })

it('accepts a Slack grant only from the configured callback and the popup that started the flow', async () => {
    const callback = 'https://console.example.test'
    const state = 'signed-state'
    const query = new URLSearchParams({ state, redirect_uri: callback + '/alert-slack-callback.html' })
    authorize.mockImplementation(async (begin: boolean) => ({
        available: true, authorizationUrl: begin ? 'https://slack.com/oauth/v2/authorize?' + query : '',
    }))
    const popup = { closed: false, close: vi.fn(), postMessage: vi.fn(), location: { replace: vi.fn() } }
    vi.stubGlobal('open', () => popup)
    const accept = vi.fn()
    render(<QueryClientProvider client={new QueryClient()}><SlackConnection onChange={accept} /></QueryClientProvider>)
    fireEvent.click(await screen.findByRole('button', { name: 'Add to Slack' }))
    await waitFor(() => expect(popup.location.replace).toHaveBeenCalled())
    const send = (source: unknown, origin: string, data: unknown) =>
        fireEvent(window, Object.assign(new Event('message'), { source, origin, data }))
    const result = { type: 'everstack.slack.result', code: 'code', state }
    send({}, callback, result)
    send(popup, 'https://other.example.test', result)
    send(popup, callback, { ...result, state: 'another-state' })
    expect(accept).not.toHaveBeenCalled()
    send(popup, callback, { type: 'everstack.slack.ready' })
    expect(popup.postMessage).toHaveBeenCalledWith({ type: 'everstack.slack.challenge', state }, callback)
    send(popup, callback, result)
    expect(accept).toHaveBeenCalledWith({ state, code: 'code' })
    expect(popup.close).toHaveBeenCalledOnce()
})
