import { ui } from '@everstack/ui'

const { Tabs, TabsList, TabsTrigger } = ui


export type SidebarMode = 'browse' | 'chat'

interface SidebarModeToggleProps {
  mode: SidebarMode
  onModeChange: (mode: SidebarMode) => void
}

export function SidebarModeToggle({ mode, onModeChange }: SidebarModeToggleProps) {
  return (
    <Tabs value={mode} onValueChange={(v) => onModeChange(v as SidebarMode)}>
      <TabsList className="w-full bg-brand-main-800/50 border border-brand-main-600 rounded p-1 h-auto gap-1">
        <TabsTrigger value="browse" className={TAB_TRIGGER_CLASS}>
          Browse
        </TabsTrigger>
        <TabsTrigger value="chat" className={TAB_TRIGGER_CLASS}>
          Chat
        </TabsTrigger>
      </TabsList>
    </Tabs>
  )
}
