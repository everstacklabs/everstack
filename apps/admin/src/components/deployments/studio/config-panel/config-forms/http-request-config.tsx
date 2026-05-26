import { Input, Label, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@everstacklabs/ui/components'
import type { HttpRequestConfig } from '../../types'

interface Props { config: HttpRequestConfig; onChange: (config: HttpRequestConfig) => void }

export function HttpRequestConfigForm({ config, onChange }: Props) {
    const headerEntries = Object.entries(config.headers ?? {})

    const updateHeader = (index: number, field: 'key' | 'value', val: string) => {
        const entries = [...headerEntries]
        const [oldKey, oldValue] = entries[index]
        if (field === 'key') {
            entries[index] = [val, oldValue]
        } else {
            entries[index] = [oldKey, val]
        }
        onChange({ ...config, headers: Object.fromEntries(entries) })
    }

    const addHeader = () => {
        onChange({ ...config, headers: { ...config.headers, '': '' } })
    }

    const removeHeader = (index: number) => {
        const entries = [...headerEntries]
        entries.splice(index, 1)
        onChange({ ...config, headers: Object.fromEntries(entries) })
    }

}
