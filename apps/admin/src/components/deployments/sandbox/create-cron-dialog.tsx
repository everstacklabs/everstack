import { useState } from 'react'
import { useCreateCron } from '@/hooks/deployments/use-sandbox'
import { toast } from '@everstack/ui/components'
import { ui } from '@everstack/ui'

const { Button, Input, Label, Dialog, DialogContent, DialogHeader, DialogTitle, DialogFooter, Switch } = ui

// The "New cron job" dialog, shared by the Activity page and the legacy tab.
export function CreateCronDialog({ sessionId, open, onOpenChange }: {
    sessionId: string
    open: boolean
    onOpenChange: (open: boolean) => void
}) {
    const [newName, setNewName] = useState('')
    const [newSchedule, setNewSchedule] = useState('')
    const [newCommand, setNewCommand] = useState('')
    const [newTimeout, setNewTimeout] = useState('300')
    const [newAutoRecreate, setNewAutoRecreate] = useState(false)
    const createMutation = useCreateCron()

    const handleCreate = () => {
        if (!newName.trim() || !newSchedule.trim() || !newCommand.trim()) {
            toast.error('Name, schedule, and command are required')
            return
        }
        createMutation.mutate(
            {
                sessionId,
                name: newName.trim(),
                schedule: newSchedule.trim(),
                command: newCommand.trim(),
                timeoutSeconds: parseInt(newTimeout, 10) || 300,
                autoRecreate: newAutoRecreate,
            },
            {
                onSuccess: () => {
                    toast.success(`Cron "${newName}" created`)
                    onOpenChange(false)
                    resetForm()
                },
                onError: (err) => toast.error(err.message),
            }
        )
    }

    const resetForm = () => {
        setNewName('')
        setNewSchedule('')
        setNewCommand('')
        setNewTimeout('300')
        setNewAutoRecreate(false)
    }

    return (
        <>
            {/* Create Cron Dialog */}
            <Dialog open={open} onOpenChange={(next) => { onOpenChange(next); if (!next) resetForm() }}>
                <DialogContent className="bg-brand-main-900 border-brand-main-600">
                    <DialogHeader>
                        <DialogTitle className="text-white light:text-brand-main-50">New Cron Job</DialogTitle>
                    </DialogHeader>
                    <div className="space-y-4 py-2">
                        <div className="space-y-1.5">
                            <Label htmlFor="cronName" className="text-xs text-white/60 light:text-black/60">Name</Label>
                            <Input
                                id="cronName"
                                value={newName}
                                onChange={(e) => setNewName(e.target.value)}
                                placeholder="e.g. health-check"
                                className="w-full"
                            />
                        </div>
                        <div className="space-y-1.5">
                            <Label htmlFor="cronSchedule" className="text-xs text-white/60 light:text-black/60">Schedule (cron expression)</Label>
                            <Input
                                id="cronSchedule"
                                value={newSchedule}
                                onChange={(e) => setNewSchedule(e.target.value)}
                                placeholder="*/5 * * * *"
                                className="w-full font-mono"
                            />
                            <p className="text-[10px] text-white/30 light:text-black/30">minute hour day-of-month month day-of-week</p>
                        </div>
                        <div className="space-y-1.5">
                            <Label htmlFor="cronCommand" className="text-xs text-white/60 light:text-black/60">Command</Label>
                            <Input
                                id="cronCommand"
                                value={newCommand}
                                onChange={(e) => setNewCommand(e.target.value)}
                                placeholder="python check.py"
                                className="w-full font-mono"
                            />
                        </div>
                        <div className="space-y-1.5">
                            <Label htmlFor="cronTimeout" className="text-xs text-white/60 light:text-black/60">Timeout (seconds)</Label>
                            <Input
                                id="cronTimeout"
                                type="number"
                                value={newTimeout}
                                onChange={(e) => setNewTimeout(e.target.value)}
                                min={1}
                                max={3600}
                                className="w-full"
                            />
                        </div>
                        <div className="flex items-center gap-2">
                            <Switch
                                checked={newAutoRecreate}
                                onCheckedChange={setNewAutoRecreate}
                            />
                            <Label className="text-xs text-white/60 light:text-black/60">Auto-recreate sandbox if destroyed</Label>
                        </div>
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => { onOpenChange(false); resetForm() }}>
                            Cancel
                        </Button>
                        <Button
                            onClick={handleCreate}
                            disabled={createMutation.isPending || !newName || !newSchedule || !newCommand}
                        >
                            {createMutation.isPending ? 'Creating...' : 'Create'}
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </>
    )
}
