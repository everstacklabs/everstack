import { useState } from 'react'
import { createFileRoute, Navigate } from '@tanstack/react-router'
import { AuthLayout } from '@/components/layout/auth-layout'
import { EverstackLogo } from '@/components/brand/everstack-logo'
import { useSession, useAcceptInvitation } from '@/hooks/auth'
import { ui } from '@everstack/ui'


export const Route = createFileRoute('/invite/$token')({
  component: AcceptInvitePage,
})

function AcceptInvitePage() {
  const { token } = Route.useParams()
  const { data: session, isLoading: sessionLoading } = useSession()

  const [name, setName] = useState('')
  const [password, setPassword] = useState('')
  const [confirmPassword, setConfirmPassword] = useState('')
  const [validationError, setValidationError] = useState<string | null>(null)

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
      setValidationError('Passwords do not match')
      return
    }

    // Validate password strength
    if (password.length < 8) {
      setValidationError('Password must be at least 8 characters')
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

  const error = validationError || acceptMutation.error
  const isLoading = acceptMutation.isPending

}
