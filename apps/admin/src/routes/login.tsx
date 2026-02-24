import { useEffect } from 'react'
import { createFileRoute, Navigate } from '@tanstack/react-router'
import { LoginForm } from '@/components/auth'
import { AuthLayout } from '@/components/layout/auth-layout'
import { useAuthMode, useSession } from '@/hooks/auth'

export const Route = createFileRoute('/login')({
    component: LoginPage,
})

function LoginPage() {
    const { data: authMode, isLoading: authModeLoading } = useAuthMode()
    const { data: session, isLoading: sessionLoading } = useSession()

    // Cloud mode: redirect to /api/auth/signin which the auth service handles.
    // The auth service redirects to the cloud dashboard, which authenticates and
    // redirects back with an exchange token.
    useEffect(() => {
        if (authMode?.mode === 'cloud' && !session?.authenticated) {
            window.location.href = '/api/auth/signin'
        }
    }, [authMode?.mode, session?.authenticated])

    // Show loading state
    if (authModeLoading || sessionLoading) {
        return (
            <AuthLayout>
                <div className="text-zinc-400">Loading...</div>
            </AuthLayout>
        )
    }

    // If already authenticated, redirect to dashboard
    if (session?.authenticated) {
        return <Navigate to="/" />
    }

    // If no users exist yet, redirect to registration
    if (authMode?.mode === 'self_hosted' && !authMode?.hasUsers) {
        return <Navigate to="/register" />
    }

    // Cloud mode: show brief redirecting state while the useEffect kicks in
    if (authMode?.mode === 'cloud') {
        return (
            <AuthLayout>
                <div className="text-center text-zinc-400">
                    <p>Redirecting to sign in...</p>
                </div>
            </AuthLayout>
        )
    }

    return (
        <AuthLayout>
            <LoginForm />
        </AuthLayout>
    )
}
