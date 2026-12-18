import { useState } from 'react'
import { replayMask } from '@/lib/replay-privacy'
import { useLogin, useRequestMagicLink } from '@/hooks/auth'
import { ui } from '@everstack/ui'
import { Link } from '@tanstack/react-router'
import {
    AuthActions,
    AuthAlt,
    AuthBadgeIcon,
    AuthField,
    AuthHeading,
    AuthNotice,
    AuthSpinner,
    AuthStrong,
    AuthTextButton,
    authLinkClass,
} from './auth-form-ui'

const { Button } = ui

export interface LoginFormProps {
    onSuccess?: () => void
}

type EmailMethod = 'password' | 'magic-link'

/**
 * Instance sign-in. One email field serves both the password and the
 * emailed-link paths; a text button switches between them.
 */
export function LoginForm({ onSuccess }: LoginFormProps) {
    const [email, setEmail] = useState('')
    const [password, setPassword] = useState('')
    const [method, setMethod] = useState<EmailMethod>('password')
    const [magicLinkEmail, setMagicLinkEmail] = useState('')
    const [magicLinkSent, setMagicLinkSent] = useState(false)

    const loginMutation = useLogin()
    const magicLinkMutation = useRequestMagicLink()

    const handlePasswordLogin = async (e: React.FormEvent) => {
        e.preventDefault()
        try {
            await loginMutation.mutateAsync({ email, password })
            if (onSuccess) {
                onSuccess()
            } else {
                window.location.href = '/'
            }
        } catch (error) {
            // Error is handled by the mutation
        }
    }

    const handleMagicLink = async (e: React.FormEvent) => {
        e.preventDefault()
        try {
            await magicLinkMutation.mutateAsync({ email })
            setMagicLinkEmail(email)
            setMagicLinkSent(true)
        } catch (error) {
            // Error is handled by the mutation
        }
    }

    const error = loginMutation.error || magicLinkMutation.error
    const isLoading = loginMutation.isPending || magicLinkMutation.isPending
    const usingPassword = method === 'password'

    const errorNotice = error ? (
        <AuthNotice tone="error" focusOnShow {...replayMask}>
            {(error as Error).message || 'An error occurred'}
        </AuthNotice>
    ) : null

    if (!usingPassword && magicLinkSent) {
        return (
            <>
                <AuthHeading
                    badge={<AuthBadgeIcon icon="lucide:mail" />}
                    title="Check your email"
                    description={
                        <>
                            We sent a sign-in link to <AuthStrong {...replayMask}>{magicLinkEmail}</AuthStrong>.
                        </>
                    }
                />
                {errorNotice}
                <AuthActions>
                    <Button
                        type="button"
                        variant="transparent"
                        size="lg"
                        className="w-full"
                        onClick={() => {
                            setMagicLinkSent(false)
                            setMagicLinkEmail('')
                            setEmail('')
                        }}
                    >
                        Use a different email
                    </Button>
                </AuthActions>
            </>
        )
    }

    return (
        <>
            <AuthHeading
                title="Sign in to Everstack"
                description={
                    <>
                        Sign in to this instance. No account yet?{' '}
                        <Link to="/register" className={authLinkClass}>
                            Create one
                        </Link>
                    </>
                }
            />

            {errorNotice}

            <form onSubmit={usingPassword ? handlePasswordLogin : handleMagicLink} className="grid gap-4">
                <AuthField
                    id="login-email"
                    label="Email"
                    type="email"
                    placeholder="you@company.com"
                    value={email}
                    onChange={(e) => setEmail(e.target.value)}
                    required
                    autoComplete="username"
                />
                {usingPassword ? (
                    <AuthField
                        id="login-password"
                        label="Password"
                        type="password"
                        value={password}
                        onChange={(e) => setPassword(e.target.value)}
                        required
                        autoComplete="current-password"
                    />
                ) : null}
                <Button type="submit" size="lg" className="w-full" disabled={isLoading} aria-busy={isLoading || undefined}>
                    {isLoading ? <AuthSpinner /> : null}
                    {usingPassword
                        ? isLoading
                            ? 'Signing in'
                            : 'Sign in'
                        : isLoading
                          ? 'Sending link'
                          : 'Email me a sign-in link'}
                </Button>
            </form>

            <AuthAlt>
                <AuthTextButton onClick={() => setMethod(usingPassword ? 'magic-link' : 'password')}>
                    {usingPassword ? 'Email me a sign-in link instead' : 'Sign in with a password instead'}
                </AuthTextButton>
            </AuthAlt>
        </>
    )
}
