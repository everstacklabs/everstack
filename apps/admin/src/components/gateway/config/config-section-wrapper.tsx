import { SettingsCard } from '@/components/deployments/sandbox/settings-rows'
import type { ConfigSectionName } from '@/server/gateway-config'

interface ConfigSectionWrapperProps {
    title: string
    description: string
    section: ConfigSectionName
    // Kept on the prop type because the route still threads YAML state
    // through. The YAML editor itself is hidden , form is the only
    // surface , but ripping the plumbing out is post-release work.
    yamlContent: string
    onYAMLChange: (yaml: string) => void
    children: React.ReactNode
}

export function ConfigSectionWrapper({
    title,
    description,
    children,
    section,
}: ConfigSectionWrapperProps) {
    return (
        <SettingsCard id={`gateway-config-${section}`} title={title} sub={description}>
            <div className="py-3 [&_[data-slot=label]]:text-[13px] [&_[data-slot=label]]:font-normal [&_[data-slot=label]]:text-brand-main-100">{children}</div>
        </SettingsCard>
    )
}
