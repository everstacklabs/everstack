import { useState } from 'react'
import { createFileRoute, Navigate } from '@tanstack/react-router'
import { AuthLayout } from '@/components/layout/auth-layout'
import {
  AuthField,
  AuthFieldError,
  AuthHeading,
  AuthNotice,
  AuthSpinner,
} from '@/components/auth/auth-form-ui'
import { useSession, useAcceptInvitation } from '@/hooks/auth'
import { ui } from '@everstack/ui'

const { Button } = ui

type ValidationError = { field: 'password' | 'confirm-password'; message: string }

export const Route = createFileRoute('/invite/$token')({
  component: AcceptInvitePage,
})

function AcceptInvitePage() {
  const { token } = Route.useParams()
  const { data: session, isLoading: sessionLoading } = useSession()

  const [name, setName] = useState('')
  const [password, setPassword] = useState('')
  const [confirmPassword, setConfirmPassword] = useState('')
  const [validationError, setValidationError] = useState<ValidationError | null>(null)

  const acceptMutation = useAcceptInvitation()

  // If already authenticated, redirect to dashboard
  if (!sessionLoading && session?.authenticated) {
    return <Navigate to="/" />
  }

  const handleAccept = async (e: React.FormEvent) => {
    e.preventDefault()
    setValidationError(null)

    // Validate password match
    if (password !== confirmPassword) {
      setValidationError({ field: 'confirm-password', message: 'Passwords do not match' })
      return
    }

    // Validate password strength
    if (password.length < 8) {
      setValidationError({ field: 'password', message: 'Password must be at least 8 characters' })
      return
    }

    try {
      await acceptMutation.mutateAsync({
        token,
        password,
        name: name || undefined
      })
      window.location.href = '/'
    } catch (error) {
      // Error is handled by the mutation
    }
  }

  // A failed check shows under its field; the server's answer shows on top.
  const serverError = validationError ? null : acceptMutation.error
  const isLoading = acceptMutation.isPending
  const fieldError = (field: ValidationError['field']) =>
    validationError?.field === field ? (
      <AuthFieldError>{validationError.message}</AuthFieldError>
    ) : undefined

  return (
    <AuthLayout>
      <AuthHeading
        title="Join the team"
        description="You've been invited to join this Everstack instance."
      />

      {serverError ? (
        <AuthNotice tone="error" focusOnShow>
          {(serverError as Error).message || 'An error occurred'}
        </AuthNotice>
      ) : null}

      <form onSubmit={handleAccept} className="grid gap-4">
        <AuthField
          id="name"
          label={
            <>
              Name <span className="font-normal text-brand-main-200">(optional)</span>
            </>
          }
          type="text"
          placeholder="John Doe"
          value={name}
          onChange={(e) => setName(e.target.value)}
          autoComplete="name"
        />
        <AuthField
          id="password"
          label="Password"
          type="password"
          value={password}
          onChange={(e) => setPassword(e.target.value)}
          required
          minLength={8}
          autoComplete="new-password"
          hint="Must be at least 8 characters"
          error={fieldError('password')}
        />
        <AuthField
          id="confirm-password"
          label="Confirm password"
          type="password"
          value={confirmPassword}
          onChange={(e) => setConfirmPassword(e.target.value)}
          required
          autoComplete="new-password"
          error={fieldError('confirm-password')}
        />
        <Button
          type="submit"
          size="lg"
          className="w-full"
          disabled={isLoading}
          aria-busy={isLoading || undefined}
        >
          {isLoading ? <AuthSpinner /> : null}
          {isLoading ? 'Joining' : 'Accept invitation'}
        </Button>
      </form>
    </AuthLayout>
  )
}
