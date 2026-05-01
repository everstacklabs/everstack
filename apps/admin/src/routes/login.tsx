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

    if (authModeLoading || sessionLoading) {
        return (
            <AuthLayout>
                <div className="text-zinc-400">Loading...</div>
            </AuthLayout>
        )
    }

    if (session?.authenticated) {
        return <Navigate to="/" />
    }

    if (authMode?.mode === 'self_hosted' && !authMode?.hasUsers) {
        return <Navigate to="/register" />
    }

    // Cloud-managed instance: don't auto-redirect through /api/auth/signin.
    // The user's cloud session is still valid (we explicitly preserve it on
    // instance signout), and an auto-redirect would mint a fresh launch
    // code immediately and bounce the user right back into the instance —
    // making the just-clicked Sign Out feel like a no-op.
    //
    // Instead show an explicit "Sign in" button. The user clicks it when
    // they actually want to come back in.
    if (authMode?.mode === 'cloud') {
        return (
            <AuthLayout>
                <div className="text-center space-y-4">
                    <h2 className="text-lg font-semibold text-white">Sign in</h2>
                    <p className="text-sm text-zinc-400 max-w-sm mx-auto">
                        You're signed out of this instance. Sign in again with your Everstack account.
                    </p>
                    <button
                        type="button"
                        onClick={() => {
                            window.location.href = '/api/auth/signin'
                        }}
                        className="inline-flex items-center justify-center px-4 py-2 rounded-md text-sm font-medium bg-brand-secondary-500 hover:bg-brand-secondary-400 text-white transition-colors"
                    >
                        Continue with Everstack
                    </button>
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
