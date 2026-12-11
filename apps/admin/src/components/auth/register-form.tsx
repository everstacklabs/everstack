import { useState } from 'react'
import { replayMask } from '@/lib/replay-privacy'
import { useRegister } from '../../hooks/auth/use-auth'
import { ui } from '@everstack/ui'
import { Link } from '@tanstack/react-router'
import {
    AuthAlt,
    AuthField,
    AuthFieldError,
    AuthHeading,
    AuthNotice,
    AuthSpinner,
    authLinkClass,
} from './auth-form-ui'

const { Button } = ui

export interface RegisterFormProps {
    onSuccess?: () => void
}

type ValidationError = { field: 'password' | 'confirm-password'; message: string }

export function RegisterForm({ onSuccess }: RegisterFormProps) {
    const [email, setEmail] = useState('')
    const [password, setPassword] = useState('')
    const [confirmPassword, setConfirmPassword] = useState('')
    const [name, setName] = useState('')
    const [validationError, setValidationError] = useState<ValidationError | null>(null)

    const registerMutation = useRegister()

    const handleRegister = async (e: React.FormEvent) => {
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
            await registerMutation.mutateAsync({
                email,
                password,
                name: name || undefined
            })
            onSuccess?.()
            window.location.href = '/'
        } catch (error) {
            // Error is handled by the mutation
        }
    }

    // A failed check shows under its field; the server's answer shows on top.
    const serverError = validationError ? null : registerMutation.error
    const isLoading = registerMutation.isPending
    const fieldError = (field: ValidationError['field']) =>
        validationError?.field === field ? (
            <AuthFieldError {...replayMask}>{validationError.message}</AuthFieldError>
        ) : undefined

    return (
        <>
            <AuthHeading title="Create your account" description="Set up the administrator for this Everstack instance." />

            {serverError ? (
                <AuthNotice tone="error" focusOnShow {...replayMask}>
                    {(serverError as Error).message || 'An error occurred'}
                </AuthNotice>
            ) : null}

            <AuthNotice tone="neutral" icon="lucide:info">
                <p className="font-medium text-brand-main-50">First user registration</p>
                <p className="mt-1">This account will become the instance owner with full admin access.</p>
            </AuthNotice>

            <form onSubmit={handleRegister} className="grid gap-4">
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
                    id="email"
                    label="Email"
                    type="email"
                    placeholder="you@company.com"
                    value={email}
                    onChange={(e) => setEmail(e.target.value)}
                    required
                    autoComplete="email"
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
                <Button type="submit" size="lg" className="w-full" disabled={isLoading} aria-busy={isLoading || undefined}>
                    {isLoading ? <AuthSpinner /> : null}
                    {isLoading ? 'Creating account' : 'Create account'}
                </Button>
            </form>

            <AuthAlt>
                Already have an account?{' '}
                <Link to="/login" search={{ returnUrl: undefined }} className={authLinkClass}>
                    Sign in
                </Link>
            </AuthAlt>
        </>
    )
}
