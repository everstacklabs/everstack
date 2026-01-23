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

    // If cloud mode, this page shouldn't be accessible
    if (authMode?.mode === 'cloud') {
        return (
            <AuthLayout>
                <div className="text-center text-zinc-400">
                    <p>This instance uses SSO for authentication.</p>
                    <p className="mt-2">
                        <a href="/api/auth/signin" className="text-brand-secondary-400 hover:underline">
                            Sign in with SSO
                        </a>
                    </p>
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
