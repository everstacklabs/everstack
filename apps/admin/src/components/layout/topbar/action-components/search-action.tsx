import { useState, useEffect, useCallback, useRef } from 'react'
import { useSearch } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { Search } from '@everstack/ui/icons'
import { type SearchAction as SearchActionType } from '../types'

const { Input } = ui

interface SearchActionProps {
    action: SearchActionType
}

// Move debounce utility outside component to prevent recreation
function debounce<T extends (...args: any[]) => any>(
    func: T,
    wait: number
): (...args: Parameters<T>) => void {
    let timeout: NodeJS.Timeout | null = null

    return (...args: Parameters<T>) => {
        if (timeout) clearTimeout(timeout)
        timeout = setTimeout(() => func(...args), wait)
    }
}

export function SearchAction({ action }: SearchActionProps) {
    const [localValue, setLocalValue] = useState('')
    const search = useSearch({ strict: false })
    const debouncedUpdateRef = useRef<((value: string) => void) | null>(null)

    // Initialize local value from URL search params on mount
    useEffect(() => {
        const urlValue = (search as any)?.[action.searchParam] || ''
        setLocalValue(urlValue)
    }, []) // Only run on mount

    // Initialize debounced function once
    useEffect(() => {
        debouncedUpdateRef.current = debounce((value: string) => {
            const currentSearch = new URLSearchParams(window.location.search)
            if (value) {
                currentSearch.set(action.searchParam, value)
            } else {
                currentSearch.delete(action.searchParam)
            }
            const newUrl = `${window.location.pathname}?${currentSearch.toString()}`
            window.history.replaceState(null, '', newUrl)
        }, action.debounceMs || 300)
    }, [action.searchParam, action.debounceMs])


    const handleChange = useCallback((value: string) => {
        setLocalValue(value)
        if (debouncedUpdateRef.current) {
            debouncedUpdateRef.current(value)
        }
    }, [])

    return (
        <div className="relative">
            <Search size={16} className="absolute left-3 top-1/2 transform -translate-y-1/2 text-white/50" />
            <Input
                key={action.key}
                type="text"
                placeholder={action.placeholder || `Search ${action.label.toLowerCase()}...`}
                value={localValue}
                onChange={(e) => handleChange(e.target.value)}
                className={`pl-10 bg-brand-main-800 border-brand-main-600 text-white placeholder:text-white/50 focus:border-brand-main-400 ${action.className || ''}`}
            />
        </div>
    )
}
