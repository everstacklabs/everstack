/**
 * The application's custom domain, as a page: the hostname, the two DNS
 * records that prove it is yours, and Verify. Disconnecting asks first.
 */
import { useHostingRedesign } from '@/lib/hosting-redesign'
import { Globe, Lock } from 'lucide-react'
import { useState } from 'react'
import { ui } from '@everstack/ui'
import { Button } from '@everstack/ui/components'
import { SkelRows } from '@everstack/ui/rows'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { ListError } from '@/components/layout/shell/list-error'
import { usePermissions } from '@/hooks/auth/use-permissions'
import { replayMask } from '@/lib/replay-privacy'
import { cn } from '@/lib/utils'
import type { AppStatus } from '@/server/sandbox-app'
import { ConsoleConfirm } from '../console-panel'
import { SETTINGS_LINK } from '../settings-rows'
import { Field, FIELD, FormFooter, Frame, META, Section } from './page-parts'
import { isWorkerApp } from './release-model'
import { Status } from './status'
import { useDeploymentAction, useDeployments } from './use-deployments'

const { Input } = ui

function hostOf(url: string | undefined): string {
  try {
    return url ? new URL(url).hostname : ''
  } catch {
    return ''
  }
}

/** One DNS record to add: its type, name and value, each selectable, the value copyable. */
function DnsRecord({ type, name, value }: { type: 'CNAME' | 'TXT'; name: string; value: string }) {
  const [copied, setCopied] = useState(false)
  return (
    <div className="flex flex-wrap items-baseline gap-x-4 gap-y-1 border-t border-[var(--es-edge)] py-2.5 first:border-t-0 first:pt-0 last:pb-0">
      <span className={cn('w-14 shrink-0 font-mono text-xs', META)}>{type}</span>
      <span className="min-w-0 flex-1 basis-48 break-all font-mono text-xs text-brand-main-100" {...replayMask}>{name}</span>
      <span className="min-w-0 flex-1 basis-48 break-all font-mono text-xs text-brand-main-100" {...replayMask}>{value}</span>
      <button
        type="button"
        aria-label={type === 'CNAME' ? 'Copy the CNAME value' : 'Copy the TXT value'}
        className={SETTINGS_LINK}
        onClick={() => {
          void navigator.clipboard?.writeText(value)
          setCopied(true)
          window.setTimeout(() => setCopied(false), 1500)
        }}
      >
        {copied ? 'Copied' : 'Copy'}
      </button>
    </div>
  )
}

export function DeploymentDomain({ sandboxId, onDone }: { sandboxId: string; onDone: () => void }) {
  const redesign = useHostingRedesign()
  const { app, error, refetch, isFetching } = useDeployments(sandboxId)
  const canEdit = usePermissions().can('resource:edit')

  if (error && !app) return <ListError title="Couldn't load this application" error={error} onRetry={refetch} retrying={isFetching} />
  if (!app) return <SkelRows count={3} label="Loading" lines={1} meta flush className="es-rule-b" />
  if (!canEdit) {
    return (
      <ListEmpty icon={Lock} title="Your role can't change the domain">
        Changing the custom domain needs a role that can edit resources. Ask an admin of this workspace.
      </ListEmpty>
    )
  }
  if (redesign && isWorkerApp(app)) {
    return (
      <ListEmpty icon={Lock} title="This worker is private" action={<Button variant="outline" onClick={onDone}>All deployments</Button>}>
        Only web services can have a custom domain.
      </ListEmpty>
    )
  }
  if (!app.published || !hostOf(app.url)) {
    return (
      <ListEmpty icon={Globe} title="Deploy first, then add a domain" action={<Button variant="outline" onClick={onDone}>All deployments</Button>}>
        A custom domain points at a published application. This sandbox has none yet.
      </ListEmpty>
    )
  }
  return <DomainForm key={app.domain ?? ''} sandboxId={sandboxId} app={app} target={hostOf(app.url)} onDone={onDone} />
}

export function DomainForm({ sandboxId, app, target, onDone }: { sandboxId: string; app: AppStatus; target: string; onDone: () => void }) {
  const [host, setHost] = useState(app.domain ?? '')
  const [asking, setAsking] = useState(false)
  const save = useDeploymentAction(sandboxId)
  const name = host.trim().toLowerCase()
  const shown = name || 'app.example.com'
  const unchanged = !!app.domain && name === app.domain && !!app.domain_verified
  return (
    <form
      noValidate
      className="flex min-h-0 flex-1 flex-col"
      onSubmit={(event) => {
        event.preventDefault()
        if (!name) return
        save.mutate({ domain: name }, { onSuccess: onDone })
      }}
    >
      <Frame title="Custom domain" sub="Serve this application at a hostname of your own, beside the address it already has.">
        <fieldset disabled={save.isPending} className="mt-6 min-w-0 space-y-7">
          <Section title="Domain">
            <Field label="Hostname" className="max-w-sm">
              <Input {...replayMask} value={host} onChange={(event) => setHost(event.target.value)} placeholder="app.example.com" spellCheck={false} autoCapitalize="none" autoCorrect="off" className={cn(FIELD, 'font-mono')} />
            </Field>
            {app.domain && (
              <p className="flex flex-wrap items-center gap-x-2.5 gap-y-1 text-[13px] text-brand-main-200">
                <span {...replayMask}>{app.domain}</span>
                <Status name={app.domain_verified ? 'succeeded' : 'error'} className="text-[13px]">
                  {app.domain_verified ? 'DNS verified' : 'DNS verification expired'}
                </Status>
              </p>
            )}
          </Section>
          <Section title="DNS records">
            <p className={cn('text-xs', META)}>
              Add both records where the domain's DNS is managed, then verify. Your operator must also route the hostname to this gateway with a matching TLS certificate.
            </p>
            <div>
              <DnsRecord type="CNAME" name={shown} value={target} />
              <DnsRecord type="TXT" name={`_everstack.${shown}`} value={`everstack=${target.split('.')[0]}`} />
            </div>
          </Section>
        </fieldset>
        <FormFooter
          label="Verify DNS"
          busyLabel="Verifying"
          icon="lucide:shield-check"
          busy={save.isPending}
          disabled={!name || unchanged}
          error={save.error}
          onCancel={onDone}
          note={!name ? 'Enter a hostname.' : unchanged ? 'This hostname is connected and verified.' : 'Both records are looked up when you verify.'}
        >
          {app.domain && (
            <Button type="button" variant="outline" disabled={save.isPending} onClick={() => setAsking(true)}>
              Disconnect
            </Button>
          )}
        </FormFooter>
      </Frame>
      <ConsoleConfirm
        open={asking}
        title={`Disconnect ${app.domain ?? 'this domain'}?`}
        description="The application stops answering at this hostname. Its own address keeps working, and you can connect the domain again later."
        confirmLabel="Disconnect"
        pending={save.isPending}
        onCancel={() => setAsking(false)}
        onConfirm={() =>
          save.mutate(
            { domain: '' },
            {
              onSuccess: onDone,
              // The form shows what went wrong.
              onError: () => setAsking(false),
            },
          )
        }
      />
    </form>
  )
}
