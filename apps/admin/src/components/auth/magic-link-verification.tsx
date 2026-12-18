import { useEffect, useState } from 'react'
import { Link } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { AuthLayout } from '@/components/layout/auth-layout'
import { useVerifyMagicLink } from '@/hooks/auth'
import { AuthAlt, AuthBadgeIcon, AuthHeading, AuthSpinner, authLinkClass } from './auth-form-ui'

const { Button } = ui

// The magic-link email opens /verify-magic-link#token=... The token rides in
// the fragment so it never reaches a server log or a Referer. It is spent
// only when the user clicks "Continue signing in", never on page load: a
// mail scanner that renders the link cannot use it up, and a link planted by
// someone else cannot silently sign the visitor into that person's account.
function readTokenFromFragment(): string {
    if (typeof window === 'undefined') return ''
    return new URLSearchParams(window.location.hash.slice(1)).get('token') ?? ''
}

export function MagicLinkVerification() {
    const [token] = useState(readTokenFromFragment)
    const verify = useVerifyMagicLink()

    useEffect(() => {
        // Drop the token from the address bar and history straight away,
        // whatever happens next.
        if (window.location.hash) {
            window.history.replaceState(window.history.state, '', window.location.pathname)
        }
    }, [])

    const continueSignIn = () => {
        if (!token || verify.isPending) return
        verify
            .mutateAsync({ token })
            .then(() => window.location.replace('/'))
            .catch(() => undefined)
    }

    const failed = !token || verify.isError

    return (
        <AuthLayout>
            <AuthHeading
                badge={<AuthBadgeIcon icon={failed ? 'lucide:link-2-off' : 'lucide:mail-check'} />}
                title={failed ? 'Link not valid' : 'Sign in to Everstack'}
                description={
                    failed
                        ? 'This sign-in link is invalid, has expired, or was already used.'
                        : 'Continue only if you requested this sign-in link.'
                }
            />
            {failed ? (
                <AuthAlt>
                    Links work once and expire after 24 hours.{' '}
                    <Link to="/login" search={{ returnUrl: undefined }} className={authLinkClass}>
                        Request a new one
                    </Link>
                </AuthAlt>
            ) : (
                <Button
                    type="button"
                    size="lg"
                    onClick={continueSignIn}
                    className="w-full"
                    disabled={verify.isPending}
                    aria-busy={verify.isPending || undefined}
                >
                    {verify.isPending ? <AuthSpinner /> : null}
                    {verify.isPending ? 'Signing in' : 'Continue signing in'}
                </Button>
            )}
        </AuthLayout>
    )
}
