import { useState } from 'react'
import { replayMask } from '@/lib/replay-privacy'
import { useRegister } from '../../hooks/auth/use-auth'
import { ui } from '@everstack/ui'
import { Link } from '@tanstack/react-router'
import { EverstackLogo } from '@/components/brand/everstack-logo'


export interface RegisterFormProps {
    onSuccess?: () => void
}

export function RegisterForm({ onSuccess }: RegisterFormProps) {
    const [email, setEmail] = useState('')
    const [password, setPassword] = useState('')
    const [confirmPassword, setConfirmPassword] = useState('')
    const [name, setName] = useState('')
    const [validationError, setValidationError] = useState<string | null>(null)

    const registerMutation = useRegister()

    const handleRegister = async (e: React.FormEvent) => {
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

    const error = validationError || registerMutation.error
    const isLoading = registerMutation.isPending

}
