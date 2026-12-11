import { createFileRoute, Navigate } from '@tanstack/react-router'
import { LoginForm } from '@/components/auth'
import { AuthHeading } from '@/components/auth/auth-form-ui'
import { AuthLayout, AuthLoadingScreen } from '@/components/layout/auth-layout'
import { useAuthMode } from '@/hooks/auth'
import { ui } from '@everstack/ui'
import {
    POST_AUTH_RETURN_URL_KEY,
    safeLocalReturnURL,
} from '@/lib/local-return-url'

const { Button } = ui

export const Route = createFileRoute('/login')({
    component: LoginPage,
    validateSearch: (search: Record<string, unknown>) => ({
        returnUrl: typeof search.returnUrl === 'string' ? search.returnUrl : undefined,
    }),
})

function LoginPage() {
    const { data: authMode, isLoading: authModeLoading } = useAuthMode()
    const { returnUrl } = Route.useSearch()
    const postLoginURL = safeLocalReturnURL(returnUrl)

    if (authModeLoading) {
        return <AuthLoadingScreen />
    }

    if (authMode?.mode === 'self_hosted' && !authMode?.hasUsers) {
        return <Navigate to="/register" />
    }

    // Cloud-managed instance: this page is the signed-out landing target
    // for the instance. It is always rendered as the "sign in to this
    // instance" page regardless of any cloud session the browser may still
    // be carrying, because:
    //
    //   - Cloud and instance sessions are independent (the Sentry/Zitadel
    //     model). The cloud being signed in does not mean this instance is
    //     signed in.
    //   - The proxied AuthService/GetSession on the instance can return
    //     `authenticated: true` based on the parent-domain cloud cookie
    //     even when there is no instance session; relying on it here
    //     would auto-navigate the user back to `/` and trigger the relay
    //     loop, defeating signout entirely.
    //   - Users explicitly click "Continue with Everstack" to consent to
    //     re-entering this instance, even if they're already cloud-authed.
    if (authMode?.mode === 'cloud') {
        return (
            <AuthLayout>
                <AuthHeading
                    title="Sign in"
                    description="You're signed out of this instance. Sign in again with your Everstack account."
                />
                <Button
                    type="button"
                    size="lg"
                    className="w-full"
                    onClick={() => {
                        window.sessionStorage.setItem(
                            POST_AUTH_RETURN_URL_KEY,
                            postLoginURL,
                        )
                        window.location.href = '/api/auth/signin'
                    }}
                >
                    Continue with Everstack
                </Button>
            </AuthLayout>
        )
    }

    return (
        <AuthLayout>
            <LoginForm onSuccess={() => { window.location.href = postLoginURL }} />
        </AuthLayout>
    )
}
