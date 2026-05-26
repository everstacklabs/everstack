import { Iconify } from '@everstacklabs/ui/icons'

interface EnvironmentCardProps {
    name: string
    description: string
    icon: string
    iconColor: string
    imageTag: string
    isCustom?: boolean
    selected: boolean
    onClick: () => void
}

export function EnvironmentCard({ name, description, icon, iconColor, imageTag, isCustom, selected, onClick }: EnvironmentCardProps) {
}
