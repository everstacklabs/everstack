import { useEffect, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { usePermissions } from '@/hooks/auth/use-permissions'
import { SANDBOX_INSTANCES_KEY } from '@/hooks/deployments/use-sandbox'
import { replayBlock } from '@/lib/replay-privacy'
import { sandboxRPC, type SandboxInstance } from '@/server/sandbox'
import { desktopEnabled } from './desktop-panel'
import { isSandboxRunning, isSandboxStopped, sandboxPhase } from './lifecycle'
import { SETTINGS_LINK, SettingsCard, SettingsRow } from './settings-rows'

const { Button, Input, Switch } = ui
type Connection = { status: string; tailscaleIp?: string; tailscaleSsh?: boolean }

function access(sandboxId: string, op: string, tailscaleAuthKey?: string, signal?: AbortSignal) {
  return sandboxRPC<unknown, Connection>('UpdateSandboxAccess', { sandboxId, op, tailscaleAuthKey }, undefined, signal)
}

export function AccessSettings({ instance }: { instance: SandboxInstance }) {
  const canEdit = usePermissions().can('resource:edit')
  const client = useQueryClient()
  const [saving, setSaving] = useState(false)
  const running = isSandboxRunning(instance)
  const stable = running || isSandboxStopped(instance) || sandboxPhase(instance) === 'archived'
  const enabled = desktopEnabled(instance)
  const refresh = async () => {
    await Promise.all([
      client.invalidateQueries({ queryKey: SANDBOX_INSTANCES_KEY }),
      client.invalidateQueries({ queryKey: ['sandbox-instance'], predicate: (q) => q.queryKey[2] === instance.id }),
    ])
  }
  const change = async (on: boolean) => {
    setSaving(true)
    try {
      await access(instance.id, on ? 'desktop/enable' : 'desktop/disable')
      await refresh()
      toast.success(on ? 'Desktop enabled' : 'Desktop access disabled')
    } catch {
      toast.error('Could not change Desktop access. Check the sandbox state and image support.')
    } finally {
      setSaving(false)
    }
  }

  return (
    <>
      <SettingsCard id="desktop" title="Desktop" headline={enabled ? 'Desktop enabled' : 'Desktop off'}
        sub={running ? 'Open the display from Console. Turning access off ends control and leaves apps running.' : 'Changes apply on the next start. Your saved files stay in place.'}>
        <SettingsRow label="Allow desktop access" detail="View the screen and share control with automation.">
          <Switch aria-label="Allow desktop access" checked={enabled} disabled={!canEdit || !stable || saving} onCheckedChange={change} />
        </SettingsRow>
        {enabled && running && canEdit && <SettingsRow label="Console">
          <Link className={SETTINGS_LINK} to="/deployments/sandboxes/$sandboxId" params={{ sandboxId: instance.id }} search={{ panel: 'desktop' }}>Open desktop</Link>
        </SettingsRow>}
      </SettingsCard>
      <Tailnet key={String(running) + instance.billingStartedAt} instance={instance} running={running} stable={stable} canEdit={canEdit} refresh={refresh} />
    </>
  )
}

function Tailnet({ instance, running, stable, canEdit, refresh }: {
  instance: SandboxInstance; running: boolean; stable: boolean; canEdit: boolean; refresh: () => Promise<void>
}) {
  const [connection, setConnection] = useState<Connection>()
  const [key, setKey] = useState('')
  const [busy, setBusy] = useState('')
  const [error, setError] = useState('')
  const id = instance.id
  const saved = instance.config?.tailscale_auto_join === true
  const network = instance.config?.network_mode ?? instance.config?.networkMode
  const restricted = network === 'deny' || network === 'whitelist' || instance.config?.network_block_all === true
  const connected = running && connection?.status === 'connected'
  const ssh = connected && !!connection?.tailscaleSsh
  const command = 'ssh sandbox@' + connection?.tailscaleIp

  useEffect(() => {
    if (!running || !canEdit) return
    const abort = new AbortController()
    setBusy('status')
    access(id, 'tailscale/status', undefined, abort.signal).then(
      (c) => { if (!abort.signal.aborted) setConnection(c) },
      () => { if (!abort.signal.aborted) setError('Could not check Tailscale. Try Refresh.') },
    ).finally(() => { if (!abort.signal.aborted) setBusy('') })
    return () => abort.abort()
  }, [id, running, canEdit])

  // Keep enrollment keys out of React Query's mutation history and replay.
  const run = async (action: string) => {
    setError('')
    setBusy(action)
    const secret = action === 'join' ? key.trim() : undefined
    setKey('')
    try {
      const result = await access(id, 'tailscale/' + action, secret)
      setConnection(result)
      if (action === 'leave') await refresh()
    } catch (e) {
      const reason = e instanceof Error ? e.message : ''
      setError(reason.includes('active paid sandbox plan') ? 'Tailscale requires an active paid sandbox plan.'
        : action === 'join' ? 'Could not join. Check your auth key, device approval and internet access, then refresh.'
        : 'Could not update Tailscale. Refresh to check the connection.')
    } finally {
      setBusy('')
    }
  }
  const headline = !canEdit ? 'Edit permission required' : !running ? 'Sandbox offline'
    : connected ? 'Connected to your tailnet' : busy === 'join' ? 'Joining your tailnet…'
    : connection ? 'Disconnected' : busy ? 'Checking connection…' : 'Connection unknown'
  return (
    <SettingsCard id="tailscale" title="Tailscale" headline={headline}
      action={running && canEdit && <button className={SETTINGS_LINK} disabled={!!busy} onClick={() => run('status')}>Refresh</button>}
      sub={!running ? 'Start the sandbox to connect.' : connected ? 'Use another device on this tailnet.' : 'Requires a paid plan and internet access.'}>
      {canEdit && <div {...replayBlock}>
        {running && !connected && restricted && <SettingsRow label="This network blocks Tailscale." />}
        {running && connection && !connected && !restricted && (
          <div className="space-y-2 py-3">
            <p className="text-xs leading-5 text-brand-main-300">
              <a className={SETTINGS_LINK} href="https://login.tailscale.com/admin/settings/keys" target="_blank" rel="noreferrer">Generate an auth key</a> for a trusted sandbox. Use a one-time ephemeral key for this run. Incoming connections start blocked.
            </p>
            <form className="flex flex-wrap gap-2" onSubmit={(e) => { e.preventDefault(); if (!busy && key.trim()) void run('join') }}>
              <Input aria-label="Tailscale auth key" className="min-w-0 flex-1 basis-40 font-mono" type="password" autoComplete="off"
                spellCheck={false} placeholder="tskey-auth-…" value={key} onChange={(e) => setKey(e.target.value)} disabled={!!busy} />
              <Button type="submit" size="sm" variant="outline" disabled={!!busy || !key.trim()}>{busy === 'join' ? 'Joining…' : 'Join tailnet'}</Button>
            </form>
          </div>
        )}
        {connected && <>
          <SettingsRow label="Tailscale IP"><code className="text-xs">{connection?.tailscaleIp}</code></SettingsRow>
          <SettingsRow label="Tailscale SSH"
            detail={<>Turning this on allows incoming traffic under your <a className={SETTINGS_LINK} href="https://login.tailscale.com/admin/acls" target="_blank" rel="noreferrer">tailnet policy</a>. Restrict access to TCP 22 and allow SSH as sandbox.</>}>
            <Switch aria-label="Tailscale SSH" checked={ssh} disabled={!!busy} onCheckedChange={(v) => run(v ? 'ssh/enable' : 'ssh/disable')} />
          </SettingsRow>
          {ssh && <SettingsRow label={<code className="text-xs">{command}</code>}>
            <button className={SETTINGS_LINK} onClick={() => navigator.clipboard.writeText(command).then(() => toast.success('SSH command copied'), () => toast.error('Could not copy'))}>Copy command</button>
          </SettingsRow>}
        </>}
        {(connected || saved) && <SettingsRow label={saved ? 'Join on startup' : 'Connected for this run'}
          detail={saved ? 'Disconnect to remove the saved key and stop automatic enrollment.' : 'Join again after a stop and start.'}>
          <Button size="sm" variant="outline" disabled={!!busy || !stable} onClick={() => run('leave')}>{connected ? 'Disconnect' : 'Remove saved key'}</Button>
        </SettingsRow>}
        {error && <p className="py-2 text-xs text-danger" role="alert">{error}</p>}
      </div>}
    </SettingsCard>
  )
}
