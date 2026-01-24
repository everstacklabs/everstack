import { useState } from 'react'
import { Switch, Label, Input, Button, Badge } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import type { CORSConfig } from './types'

interface CORSFormProps {
    config: CORSConfig
    onChange: (config: CORSConfig) => void
}

// Common HTTP methods for suggestions
const COMMON_METHODS = ['GET', 'POST', 'PUT', 'DELETE', 'OPTIONS', 'PATCH', 'HEAD']
// Common headers for suggestions
const COMMON_HEADERS = ['*', 'Content-Type', 'Authorization', 'X-Request-ID', 'X-API-Key']

function TagInput({
    label,
    description,
    values,
    onChange,
    suggestions,
}: {
    label: string
    description?: string
    values: string[]
    onChange: (values: string[]) => void
    suggestions?: string[]
}) {
    const [inputValue, setInputValue] = useState('')

    const addValue = (value: string) => {
        const trimmed = value.trim()
        if (trimmed && !values.includes(trimmed)) {
            onChange([...values, trimmed])
        }
        setInputValue('')
    }

    const removeValue = (value: string) => {
        onChange(values.filter((v) => v !== value))
    }

    const handleKeyDown = (e: React.KeyboardEvent) => {
        if (e.key === 'Enter' || e.key === ',') {
            e.preventDefault()
            addValue(inputValue)
        }
    }

    return (
        <div className="grid gap-2">
            <Label className="text-white">{label}</Label>

            {/* Tags */}
            <div className="flex flex-wrap gap-1.5 min-h-[32px] p-2 bg-brand-main-700/30 border border-brand-main-600 rounded-md">
                {values.map((value) => (
                    <Badge
                        key={value}
                        variant="secondary"
                        className="flex items-center gap-1 bg-brand-main-600 text-brand-main-50"
                    >
                        {value}
                        <button
                            type="button"
                            onClick={() => removeValue(value)}
                            className="hover:text-red-400 transition-colors"
                        >
                            <Iconify.Icon icon="mdi:close" className="h-3 w-3" />
                        </button>
                    </Badge>
                ))}
                <Input
                    value={inputValue}
                    onChange={(e) => setInputValue(e.target.value)}
                    onKeyDown={handleKeyDown}
                    onBlur={() => inputValue && addValue(inputValue)}
                    placeholder="Type and press Enter..."
                    className="flex-1 min-w-[120px] border-0 bg-transparent p-0 h-6 text-sm focus-visible:ring-0"
                />
            </div>

            {/* Suggestions */}
            {suggestions && suggestions.length > 0 && (
                <div className="flex flex-wrap gap-1">
                    {suggestions
                        .filter((s) => !values.includes(s))
                        .slice(0, 5)
                        .map((suggestion) => (
                            <Button
                                key={suggestion}
                                type="button"
                                variant="ghost"
                                size="sm"
                                className="h-6 px-2 text-xs text-brand-main-200 hover:text-white"
                                onClick={() => addValue(suggestion)}
                            >
                                + {suggestion}
                            </Button>
                        ))}
                </div>
            )}

            {description && (
                <p className="text-xs text-brand-main-200">{description}</p>
            )}
        </div>
    )
}

export function CORSForm({ config, onChange }: CORSFormProps) {
    const updateConfig = (updates: Partial<CORSConfig>) => {
        onChange({ ...config, ...updates })
    }

    return (
        <div className="space-y-6">
            {/* Enable Toggle */}
            <div className="flex items-center justify-between">
                <div>
                    <Label className="text-white">Enable CORS</Label>
                    <p className="text-sm text-brand-main-200 mt-0.5">
                        Allow cross-origin requests
                    </p>
                </div>
                <Switch
                    checked={config.enabled}
                    onCheckedChange={(enabled) => updateConfig({ enabled })}
                />
            </div>

            {config.enabled && (
                <>
                    {/* Allowed Origins */}
                    <TagInput
                        label="Allowed Origins"
                        description="Use * to allow all origins"
                        values={config.allowedOrigins ?? []}
                        onChange={(allowedOrigins) => updateConfig({ allowedOrigins })}
                        suggestions={['*', 'http://localhost:3000', 'https://example.com']}
                    />

                    {/* Allowed Methods */}
                    <TagInput
                        label="Allowed Methods"
                        values={config.allowedMethods ?? []}
                        onChange={(allowedMethods) => updateConfig({ allowedMethods })}
                        suggestions={COMMON_METHODS}
                    />

                    {/* Allowed Headers */}
                    <TagInput
                        label="Allowed Headers"
                        description="Use * to allow all headers"
                        values={config.allowedHeaders ?? []}
                        onChange={(allowedHeaders) => updateConfig({ allowedHeaders })}
                        suggestions={COMMON_HEADERS}
                    />

                    {/* Exposed Headers */}
                    <TagInput
                        label="Exposed Headers"
                        description="Headers that can be accessed by the client"
                        values={config.exposedHeaders ?? []}
                        onChange={(exposedHeaders) => updateConfig({ exposedHeaders })}
                        suggestions={['X-Request-ID', 'X-RateLimit-Remaining']}
                    />

                    {/* Allow Credentials */}
                    <div className="flex items-center justify-between">
                        <div>
                            <Label className="text-white">Allow Credentials</Label>
                            <p className="text-sm text-brand-main-200 mt-0.5">
                                Allow cookies and authorization headers
                            </p>
                        </div>
                        <Switch
                            checked={config.allowCredentials}
                            onCheckedChange={(allowCredentials) => updateConfig({ allowCredentials })}
                        />
                    </div>

                    {/* Max Age */}
                    <div className="grid gap-2">
                        <Label className="text-white">Preflight Max Age</Label>
                        <Input
                            value={config.maxAge ?? ''}
                            onChange={(e) => updateConfig({ maxAge: e.target.value })}
                            placeholder="3600"
                            className="bg-brand-main-700/50 border-brand-main-500 text-white"
                        />
                        <p className="text-xs text-brand-main-200">
                            How long to cache preflight responses (in seconds)
                        </p>
                    </div>
                </>
            )}
        </div>
    )
}
