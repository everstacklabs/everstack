// @vitest-environment jsdom

import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { InlineFirstRequest } from './first-request'

const navigate = vi.fn()
const mutateAsync = vi.fn()
const deleteKey = vi.fn()

vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => navigate,
}))

vi.mock('@/hooks/vault/use-api-keys', () => ({
  useCreateApiKey: () => ({ mutateAsync, isPending: false }),
  useDeleteApiKey: () => ({ mutateAsync: deleteKey, isPending: false }),
}))

vi.mock('@/lib/api-url', () => ({
  getApiBaseUrl: () => 'https://acme.eu-gra-1.everstack.ai',
}))

function renderRunner(props: Partial<Parameters<typeof InlineFirstRequest>[0]>) {
  const onKey = vi.fn()
  render(
    <InlineFirstRequest
      activePath="gateway"
      firstAgentId={null}
      model="@openai/gpt-4.1-mini"
      testKey={{ id: 'key-1', secret: 'sk-test-key' }}
      onKey={onKey}
      {...props}
    />,
  )
  return { onKey }
}

describe('InlineFirstRequest', () => {
  afterEach(() => {
    cleanup()
    vi.unstubAllGlobals()
    navigate.mockReset()
    mutateAsync.mockReset()
    deleteKey.mockReset()
  })

  it('points to the provider page instead of sending when nothing is routable', () => {
    const fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)
    renderRunner({ model: null })

    expect(screen.getByText('No model to send to yet')).toBeTruthy()
    expect(screen.queryByText('Send test request')).toBeNull()
    fireEvent.click(screen.getByText('Connect a provider'))
    expect(navigate).toHaveBeenCalledWith({ to: '/vault/llm-providers' })
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('sends a chat completion and shows the reply, model and latency', async () => {
    const fetchMock = vi.fn(
      async () =>
        new Response(
          JSON.stringify({
            model: 'gpt-4.1-mini-2025-04-14',
            choices: [{ message: { content: 'Hello from Everstack!' } }],
          }),
          { status: 200 },
        ),
    )
    vi.stubGlobal('fetch', fetchMock)
    renderRunner({})

    fireEvent.click(screen.getByText('Send test request'))

    expect(await screen.findByText('Hello from Everstack!')).toBeTruthy()
    expect(screen.getByText('gpt-4.1-mini-2025-04-14')).toBeTruthy()
    expect(screen.getByText(/^\d+ ms$/)).toBeTruthy()

    const [url, init] = fetchMock.mock.calls[0] as unknown as [
      string,
      RequestInit,
    ]
    expect(url).toBe('https://acme.eu-gra-1.everstack.ai/v1/chat/completions')
    expect(JSON.parse(String(init.body)).model).toBe('@openai/gpt-4.1-mini')
    // The existing key is reused; no new key is minted.
    expect(mutateAsync).not.toHaveBeenCalled()
  })

  it('explains a provider auth failure and links to the providers page', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(
        async () =>
          // The gateway's real shape for an upstream 401 (FailedPrecondition
          // rendered by the /v1 OpenAI layer as HTTP 500).
          new Response(
            JSON.stringify({
              error: {
                message:
                  'the upstream provider (anthropic) rejected the configured API key: anthropic returned 401: invalid x-api-key (type=authentication_error)',
                type: 'api_error',
                param: null,
                code: null,
              },
            }),
            { status: 500 },
          ),
      ),
    )
    renderRunner({})

    fireEvent.click(screen.getByText('Send test request'))

    expect(
      await screen.findByText('Your provider rejected its API key'),
    ).toBeTruthy()
    expect(screen.getByText(/Anthropic refused the key/)).toBeTruthy()
    // The gateway's own words are kept behind the details disclosure.
    expect(screen.getByText(/Gateway response \(500\)/)).toBeTruthy()
    expect(screen.getByText(/rejected the configured API key/)).toBeTruthy()
    fireEvent.click(screen.getByText('Open providers'))
    expect(navigate).toHaveBeenCalledWith({ to: '/vault/llm-providers' })
  })

  it('names the model and the fix when the gateway cannot route it', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(
        async () =>
          new Response(
            JSON.stringify({
              error: {
                code: null,
                message:
                  'model not found: gpt-4.1-mini (no provider found for model (model may not be activated or configured))',
                param: null,
                type: 'invalid_request_error',
              },
            }),
            { status: 404 },
          ),
      ),
    )
    renderRunner({})

    fireEvent.click(screen.getByText('Send test request'))

    expect(
      await screen.findByText('gpt-4.1-mini is not available here'),
    ).toBeTruthy()
    expect(screen.getByText(/No connected provider serves gpt-4.1-mini/)).toBeTruthy()
    // The raw JSON only lives behind the closed details disclosure.
    const raw = screen.getByText(/"invalid_request_error"/)
    expect(raw.closest('details')?.open).toBe(false)
    expect(screen.getByText('Open providers')).toBeTruthy()
  })

  it('revokes the rejected key before offering a fresh one', async () => {
    deleteKey.mockResolvedValue({})
    vi.stubGlobal(
      'fetch',
      vi.fn(
        async () =>
          new Response(
            JSON.stringify({ error: { message: 'invalid api key' } }),
            { status: 401 },
          ),
      ),
    )
    const { onKey } = renderRunner({})

    fireEvent.click(screen.getByText('Send test request'))

    expect(
      await screen.findByText('This API key was not accepted'),
    ).toBeTruthy()
    fireEvent.click(screen.getByText('Use a new key'))
    await waitFor(() => expect(onKey).toHaveBeenCalledWith(null))
    expect(deleteKey).toHaveBeenCalledWith('key-1')
    expect(mutateAsync).not.toHaveBeenCalled()
  })

  it('keeps the key and says so when revoking it fails', async () => {
    deleteKey.mockRejectedValue(new Error('boom'))
    vi.stubGlobal(
      'fetch',
      vi.fn(
        async () =>
          new Response(
            JSON.stringify({ error: { message: 'invalid api key' } }),
            { status: 401 },
          ),
      ),
    )
    const { onKey } = renderRunner({})

    fireEvent.click(screen.getByText('Send test request'))
    fireEvent.click(await screen.findByText('Use a new key'))

    expect(
      await screen.findByText(/Could not remove the rejected key/),
    ).toBeTruthy()
    expect(onKey).not.toHaveBeenCalled()
  })
})
