import { useState } from 'react'
import { Button } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import type { ViewMode } from './types'
import { YAMLEditor } from './yaml-editor'
import type { ConfigSectionName } from '@/server/gateway-config'

interface ConfigSectionWrapperProps {
    title: string
    description: string
    section: ConfigSectionName
    yamlContent: string
    onYAMLChange: (yaml: string) => void
    children: React.ReactNode
}

export function ConfigSectionWrapper({
    title,
    description,
    section,
    yamlContent,
    onYAMLChange,
    children,
}: ConfigSectionWrapperProps) {
    const [viewMode, setViewMode] = useState<ViewMode>('form')

    return (
        <div className="border border-brand-main-600 rounded-lg bg-brand-main-800/30">
            <div className="flex items-start justify-between p-4 pb-0">
                <div>
                    <h2 className="text-white text-lg font-semibold">{title}</h2>
                    <p className="text-brand-main-100 text-sm mt-0.5">
                        {description}
                    </p>
                </div>
                <div className="flex items-center bg-brand-main-700/50 rounded-sm border border-brand-main-500">
                    <Button
                        variant={viewMode === 'form' ? 'secondary' : 'ghost'}
                        size="xs"
                        className="rounded-l-sm rounded-r-none text-[10px]"
                        onClick={() => setViewMode('form')}
                    >
                        <Iconify.Icon icon="mdi:form-textbox" className="h-2.5 w-2.5 -mr-0.5" />
                        Form
                    </Button>
                    <Button
                        variant={viewMode === 'yaml' ? 'secondary' : 'ghost'}
                        size="xs"
                        className="rounded-r-sm rounded-l-none text-[10px]"
                        onClick={() => setViewMode('yaml')}
                    >
                        <Iconify.Icon icon="mdi:code-braces" className="h-2.5 w-2.5 -mr-0.5" />
                        YAML
                    </Button>
                </div>
            </div>
            <div className="p-4">
                {viewMode === 'form' ? (
                    children
                ) : (
                    <YAMLEditor
                        value={yamlContent}
                        onChange={onYAMLChange}
                        section={section}
                        height="500px"
                    />
                )}
            </div>
        </div>
    )
}
