import { createFileRoute, Navigate } from '@tanstack/react-router'
import { RegisterForm } from '@/components/auth'
import { AuthHeading } from '@/components/auth/auth-form-ui'
import { AuthLayout, AuthLoadingScreen } from '@/components/layout/auth-layout'
import { useAuthMode, useSession } from '@/hooks/auth'

export const Route = createFileRoute('/register')({
  component: RegisterPage,
})

function RegisterPage() {
  const { data: authMode, isLoading: authModeLoading } = useAuthMode()
  const { data: session, isLoading: sessionLoading } = useSession()

  // Show loading state
  if (authModeLoading || sessionLoading) {
    return <AuthLoadingScreen />
  }

  // If already authenticated, redirect to dashboard
  if (session?.authenticated) {
    return <Navigate to="/" />
  }

  // If users already exist, redirect to login
  if (authMode?.hasUsers) {
    return <Navigate to="/login" search={{ returnUrl: undefined }} />
  }

  // If cloud mode, registration is not available
  if (authMode?.mode === 'cloud') {
    return (
      <AuthLayout>
        <AuthHeading
          title="This instance uses SSO for authentication"
          description="Registration is managed by your identity provider."
        />
      </AuthLayout>
    )
  }

  return (
    <AuthLayout>
      <RegisterForm />
    </AuthLayout>
  )
}
