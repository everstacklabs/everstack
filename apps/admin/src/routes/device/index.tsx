import { createFileRoute } from '@tanstack/react-router'
import { useCallback, useEffect, useMemo, useState } from 'react'
import { createAuthClient } from '@everstack/admin-core'
import { ui } from '@everstack/ui'
import { Icon } from '@iconify/react'
import {
  AuthActions,
  AuthBadgeIcon,
  AuthField,
  AuthHeading,
  AuthNotice,
  AuthSpinner,
  AuthStrong,
} from '@/components/auth/auth-form-ui'
import { AuthLayout, AuthLoadingScreen } from '@/components/layout/auth-layout'
import { useSession } from '@/hooks/auth'

const { Button } = ui

export const Route = createFileRoute('/device/')({
  component: DeviceAuthorizationPage,
  validateSearch: (search: Record<string, unknown>) => ({
    code: typeof search.code === 'string' ? search.code : undefined,
  }),
})

type DeviceState = {
  valid: boolean
  expired: boolean
  clientId: string
  scope: string
  status: string
}

function DeviceAuthorizationPage() {
  const { code: codeFromURL } = Route.useSearch()
  const { data: session, isLoading: sessionLoading } = useSession()
  const authClient = useMemo(() => createAuthClient(), [])
  const [userCode, setUserCode] = useState(formatUserCode(codeFromURL ?? ''))
  const [deviceState, setDeviceState] = useState<DeviceState | null>(null)
  const [hasValidated, setHasValidated] = useState(false)
  const [deviceLoading, setDeviceLoading] = useState(Boolean(codeFromURL))
  const [selectedOrgId, setSelectedOrgId] = useState('')
  const [isApproving, setIsApproving] = useState(false)
  const [approved, setApproved] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const authenticated = session?.authenticated === true
  const user = session?.user?.user
  const organizations = session?.user?.organizations ?? []

  const validateCode = useCallback(
    async (code: string) => {
      const formattedCode = formatUserCode(code)
      if (formattedCode.length !== 9) {
        setHasValidated(true)
        setDeviceState(null)
        setError('Enter the eight-character code from your terminal.')
        return
      }

      setDeviceLoading(true)
      setError(null)
      try {
        const response = await authClient.getDeviceAuthorizationStatus({
          userCode: formattedCode,
        })
        setDeviceState({
          valid: response.valid,
          expired: response.expired,
          clientId: response.clientId,
          scope: response.scope,
          status: response.status,
        })
      } catch (cause) {
        setDeviceState(null)
        setError(
          cause instanceof Error
            ? cause.message
            : 'Could not validate this code.',
        )
      } finally {
        setHasValidated(true)
        setDeviceLoading(false)
      }
    },
    [authClient],
  )

  useEffect(() => {
    if (codeFromURL) void validateCode(codeFromURL)
  }, [codeFromURL, validateCode])

  useEffect(() => {
    if (!sessionLoading && !authenticated) {
      const returnURL = `${window.location.pathname}${window.location.search}${window.location.hash}`
      window.location.replace(
        `/login?returnUrl=${encodeURIComponent(returnURL)}`,
      )
    }
  }, [authenticated, sessionLoading])

  useEffect(() => {
    if (!selectedOrgId && organizations.length > 0) {
      setSelectedOrgId(organizations[0].id)
    }
  }, [organizations, selectedOrgId])

  const approve = useCallback(async () => {
    if (!selectedOrgId) {
      setError('Select an organization to continue.')
      return
    }

    try {
      setIsApproving(true)
      setError(null)
      await authClient.approveDeviceAuthorization({
        userCode,
        organizationId: selectedOrgId,
      })
      setApproved(true)
    } catch (cause) {
      setError(
        cause instanceof Error ? cause.message : 'Could not authorize the CLI.',
      )
      setIsApproving(false)
    }
  }, [authClient, selectedOrgId, userCode])

  if (sessionLoading || (!authenticated && !sessionLoading)) {
    return <AuthLoadingScreen label="Checking authorization" />
  }

  // Checking a code keeps the shell, so the page does not jump to a
  // full-screen loader and back between Continue and the answer.
  if (deviceLoading && !deviceState) {
    return (
      <AuthLayout>
        <AuthHeading
          badge={<AuthBadgeIcon icon="lucide:terminal" />}
          title="Connect the Everstack CLI"
        />
        <div
          role="status"
          className="flex items-center gap-2 text-sm text-brand-main-200"
        >
          <AuthSpinner />
          Checking authorization
        </div>
      </AuthLayout>
    )
  }

  if (approved || deviceState?.status === 'authorized') {
    return (
      <AuthLayout>
        <AuthHeading
          badge={<AuthBadgeIcon icon="lucide:circle-check" />}
          title="CLI connected"
          description="Authorization is complete. Return to your terminal; this window can be closed."
        />
      </AuthLayout>
    )
  }

  if (deviceState?.status === 'denied') {
    return (
      <AuthLayout>
        <AuthHeading
          badge={<AuthBadgeIcon icon="lucide:circle-x" tone="danger" />}
          title="Request denied"
          description="This request can no longer be approved. Run evs login again to start a new one."
        />
      </AuthLayout>
    )
  }

  if (!deviceState?.valid) {
    const expired = deviceState?.expired === true
    return (
      <AuthLayout>
        <AuthHeading
          badge={
            <AuthBadgeIcon icon={expired ? 'lucide:clock' : 'lucide:terminal'} />
          }
          title={
            expired
              ? 'Authorization code expired'
              : hasValidated
                ? 'Code not recognized'
                : 'Connect the Everstack CLI'
          }
          description={
            expired
              ? 'Run evs login again in your terminal to generate a fresh code.'
              : 'Enter the code shown by evs login. Codes expire after 15 minutes.'
          }
        />

        {!expired && (
          <form
            className="grid gap-5"
            onSubmit={(event) => {
              event.preventDefault()
              void validateCode(userCode)
            }}
          >
            <AuthField
              id="device-code"
              label="Authorization code"
              value={userCode}
              onChange={(event) =>
                setUserCode(formatUserCode(event.target.value))
              }
              autoComplete="one-time-code"
              autoCapitalize="characters"
              spellCheck={false}
              autoFocus
              placeholder="XXXX-XXXX"
              className="text-center font-mono uppercase tracking-widest"
            />

            {error && (
              <AuthNotice tone="error" focusOnShow>
                {error}
              </AuthNotice>
            )}

            <Button
              type="submit"
              size="lg"
              className="w-full"
              disabled={deviceLoading || userCode.length !== 9}
              aria-busy={deviceLoading || undefined}
            >
              {deviceLoading ? <AuthSpinner /> : null}
              Continue
            </Button>
          </form>
        )}
      </AuthLayout>
    )
  }

  const clientLabel =
    deviceState.clientId === 'evs-desktop' ||
    deviceState.clientId === 'ewt-desktop'
      ? 'Everstack Desktop'
      : 'Everstack CLI'
  const selectedOrganization = organizations.find(
    (organization) => organization.id === selectedOrgId,
  )

}

function PermissionRow({ label }: { label: string }) {
  return (
    <li className="flex items-start gap-2.5 text-sm leading-5 text-brand-main-100">
      <Icon
        icon="lucide:check"
        className="mt-0.5 size-4 shrink-0 text-brand-main-200"
        aria-hidden="true"
      />
      <span>{label}</span>
    </li>
  )
}

function formatUserCode(value: string): string {
  const compact = value
    .toUpperCase()
    .replace(/[^A-Z]/g, '')
    .slice(0, 8)
  return compact.length > 4
    ? `${compact.slice(0, 4)}-${compact.slice(4)}`
    : compact
}
