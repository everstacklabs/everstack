// Add destination: where, name, what it gets, which rules send here, and a
// test whose answer stays on screen. Saving creates the destination, then
// links the chosen rules one by one (routing-writes.ts keeps each rule's
// other destinations). If a link fails the destination stays saved and only
// the failed rules are retried, each read fresh first.
import { useMemo, useState } from 'react'
import { Link } from '@tanstack/react-router'
import { Button, toast } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { ui } from '@everstack/ui'
import { FloatingPanelContent } from '@/components/layout/shell/floating-panel'
import { SlackConnection, type SlackGrant } from '@/components/observability/alerts/slack-connection'
import { destinationFor, destinations as KINDS } from '@/components/observability/alerts/destinations'
import { EmailAddressInput, addressProblem } from '@/components/observability/alerts/email-address-input'
import { addAddresses } from '@/lib/alert-email-addresses'
import {
  LOCKED_KIND_PLAN,
  clearRefusedTargetKind,
  isAlertPlanRefusal,
  noteRefusedTargetKind,
  showAlertPlanError,
  useLockedTargetKinds,
} from '@/lib/alert-plan-error'
import { useCreateNotificationTarget, useOrganizationId, useTestNotificationTarget } from '@/hooks/observability/use-alerts'
import { cleanErrorMessage } from '@/lib/feature-gate-error'
import { AlertSeverity, NotificationTargetType, type AlertRule, type NotificationTarget } from '@/server/alerts'
import { cn } from '@/lib/utils'
import { rulesForNewDestination } from './alert-routing'
import { MIN_SEVERITY_OPTIONS, joinNames, plural } from './parts'
import { TestResultLine, testEffect, testErrorMessage, useSendTest, type TestResult } from './destination-test'
import { toRoutingRule, toRoutingTarget, useRuleLinker } from './use-alert-routing'
import type { RuleLinkResult } from './routing-writes'

const { Sheet, SheetHeader, SheetTitle, SheetDescription, SheetFooter, Input, Label } = ui

const INPUT = 'h-8 w-full text-sm'
const SECTION = 'space-y-2 border-b border-[var(--es-edge)] py-4'
const HEADING = 'text-[13px] font-medium text-brand-main-50'

/** Kinds whose draft (unsaved) credential the server can test. */
const DRAFT_TESTABLE = new Set<number>([
  NotificationTargetType.SLACK,
  NotificationTargetType.DISCORD,
  NotificationTargetType.TEAMS,
  NotificationTargetType.PAGERDUTY,
  NotificationTargetType.GOOGLE_CHAT,
])

type RuleChoice = 'unrouted' | 'all' | 'none'

/** "Webhook URL" as it reads mid-sentence: "webhook URL". */
function fieldPhrase(field: string) {
  return field.charAt(0).toLowerCase() + field.slice(1)
}

export function AddDestinationPanel({ initialKind, rules, targets, onClose }: {
  initialKind?: number
  rules: AlertRule[]
  targets: NotificationTarget[]
  onClose: () => void
}) {
  const [saved, setSaved] = useState<{ target: NotificationTarget; ruleIds: string[]; results: RuleLinkResult[] }>()
  return (
    <Sheet open onOpenChange={(open) => !open && onClose()}>
      <FloatingPanelContent compact>
        {saved ? (
          <SavedView {...saved} rules={rules} onResults={(results) => setSaved({ ...saved, results })} onClose={onClose} />
        ) : (
          <DraftForm initialKind={initialKind} rules={rules} targets={targets} onClose={onClose} onSaved={setSaved} />
        )}
      </FloatingPanelContent>
    </Sheet>
  )
}

function DraftForm({ initialKind, rules, targets, onClose, onSaved }: {
  initialKind?: number
  rules: AlertRule[]
  targets: NotificationTarget[]
  onClose: () => void
  onSaved: (s: { target: NotificationTarget; ruleIds: string[]; results: RuleLinkResult[] }) => void
}) {
  const orgId = useOrganizationId()
  const locked = useLockedTargetKinds(orgId)
  const create = useCreateNotificationTarget()
  const tester = useTestNotificationTarget()
  const link = useRuleLinker()

  const [kind, setKind] = useState<number>(initialKind ?? NotificationTargetType.UNSPECIFIED)
  const [name, setName] = useState('')
  const [credential, setCredential] = useState('')
  const [grant, setGrant] = useState<SlackGrant>()
  const [webhookUrl, setWebhookUrl] = useState('')
  const [emails, setEmails] = useState<string[]>([])
  const [emailDraft, setEmailDraft] = useState('')
  const [minSeverity, setMinSeverity] = useState<number>(AlertSeverity.WARNING)
  const [test, setTest] = useState<TestResult>()
  const [saving, setSaving] = useState(false)

  const provider = destinationFor(kind)
  const native = !!provider && 'setup' in provider
  const isEmail = kind === NotificationTargetType.EMAIL
  const isWebhook = kind === NotificationTargetType.WEBHOOK

  const choices = useMemo(
    () => rulesForNewDestination(rules.map(toRoutingRule), targets.map(toRoutingTarget), minSeverity),
    [rules, targets, minSeverity],
  )
  const [choice, setChoice] = useState<RuleChoice | undefined>()
  const effectiveChoice: RuleChoice = choice ?? (choices.unrouted.length > 0 ? 'unrouted' : 'none')
  const chosenRules = effectiveChoice === 'unrouted' ? choices.unrouted : effectiveChoice === 'all' ? choices.all : []

  const credentialChanged = () => {
    setTest(undefined)
    tester.reset()
  }
  const draftTestable = native && DRAFT_TESTABLE.has(kind) && !grant && credential.trim() !== ''
  // A failed draft test holds the save until the credential changes or a test passes.
  const testFailed = !!test && !test.ok
  const ready =
    !!provider &&
    name.trim() !== '' &&
    (!native || !!grant || credential.trim() !== '') &&
    (!isWebhook || webhookUrl.trim() !== '') &&
    (!isEmail || emails.length > 0 || emailDraft.trim() !== '') &&
    !testFailed

  function sendDraftTest() {
    tester.mutate(
      { draftType: kind as NotificationTargetType, destinationCredential: credential.trim() },
      {
        onSuccess: (r) => setTest({ ok: r.success, message: r.message, at: new Date() }),
        onError: (e) => setTest({ ok: false, failed: true, message: testErrorMessage(e), at: new Date() }),
      },
    )
  }

  async function submit(e: React.FormEvent) {
    e.preventDefault()
    if (!ready || saving) return
    let addresses: string[] | undefined
    if (isEmail) {
      const result = addAddresses(emails, emailDraft)
      const problem = addressProblem(result)
      if (problem) return void toast.error(problem)
      if (result.addresses.length === 0) return void toast.error('Add at least one email address.')
      setEmails(result.addresses)
      setEmailDraft('')
      addresses = result.addresses
    }
    setSaving(true)
    let target: NotificationTarget | undefined
    try {
      const res = await create.mutateAsync({
        name: name.trim(),
        targetType: kind,
        minSeverity,
        enabled: true,
        webhookUrl: isWebhook ? webhookUrl.trim() : undefined,
        destinationCredential: native && !grant ? credential.trim() : undefined,
        slackGrant: grant,
        emailAddresses: addresses,
      })
      target = res.target
      clearRefusedTargetKind(kind, orgId)
    } catch (error) {
      // A Slack grant is single use; a refused save needs a new one.
      if (grant) setGrant(undefined)
      noteRefusedTargetKind(error, kind, NotificationTargetType.EMAIL, orgId)
      showAlertPlanError(error, 'target')
      setSaving(false)
      return
    }
    if (!target) {
      setSaving(false)
      toast.error('The destination saved but the server did not return it. Check Alerts before adding it again.')
      onClose()
      return
    }
    const ruleIds = chosenRules.map((r) => r.id)
    const results = ruleIds.length > 0 ? await link(ruleIds, target.id, (id) => rules.find((r) => r.id === id)?.targetIds) : []
    setSaving(false)
    if (results.every((r) => r.ok) && ruleIds.length > 0 && test?.ok) {
      toast.success(`${target.name} added, ${plural(ruleIds.length, 'rule')} send there`)
      onClose()
      return
    }
    onSaved({ target, ruleIds, results })
  }

  return (
    <>
      <SheetHeader>
        <SheetTitle className="flex items-center gap-2">
          {provider && <Iconify.Icon icon={provider.icon} aria-hidden className="size-4" />}
          New alert destination
        </SheetTitle>
        <SheetDescription className="sr-only">Choose where alerts go, what this destination gets and which rules send to it.</SheetDescription>
      </SheetHeader>
      {!provider ? (
        <div className="overflow-y-auto px-4 pb-6">
          <p className="py-4 text-[13px] text-brand-main-200">Where should alerts go?</p>
          <div className="grid grid-cols-2 gap-2">
            {KINDS.map((k) => (
              <button
                type="button"
                key={k.id}
                onClick={() => setKind(k.type)}
                className="flex min-h-14 items-center gap-2 rounded-lg bg-[var(--es-control-bg)] px-3 text-left text-[13px] font-medium text-brand-main-50 shadow-[inset_0_0_0_0.5px_var(--es-edge)] outline-none hover:bg-[var(--es-hover)] focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]"
              >
                <Iconify.Icon icon={k.icon} aria-hidden className="size-4 shrink-0" />
                <span className="flex-1">{k.label}</span>
                {locked.has(k.type) && <span className="text-[11px] text-brand-main-400">{LOCKED_KIND_PLAN}</span>}
              </button>
            ))}
          </div>
        </div>
      ) : (
        <form onSubmit={submit} className="flex min-h-0 flex-1 flex-col">
          <div className="min-h-0 flex-1 overflow-y-auto px-4 pb-8">
            {create.error && !isAlertPlanRefusal(create.error, 'target') && (
              <p role="alert" className="mt-4 rounded-md bg-danger-surface px-3 py-2 text-[13px] text-danger">
                Couldn’t add it. {cleanErrorMessage(create.error)}
              </p>
            )}
            <div className={SECTION}>
              <div className="flex items-center justify-between">
                <p className={HEADING}>Where</p>
                <span className="flex items-center gap-2 text-xs text-brand-main-400">
                  {provider.label}
                  {initialKind === undefined && (
                    <button
                      type="button"
                      className="text-brand-main-200 underline decoration-dashed underline-offset-4 hover:text-brand-main-50"
                      onClick={() => {
                        setKind(NotificationTargetType.UNSPECIFIED)
                        setCredential('')
                        setGrant(undefined)
                        setWebhookUrl('')
                        setEmails([])
                        setEmailDraft('')
                        credentialChanged()
                        create.reset()
                      }}
                    >
                      Change
                    </button>
                  )}
                </span>
              </div>
              {kind === NotificationTargetType.SLACK && (
                <SlackConnection
                  grant={grant}
                  onChange={(g) => {
                    setGrant(g)
                    setCredential('')
                    credentialChanged()
                  }}
                />
              )}
              {native && !grant && (
                <div className="space-y-1.5">
                  <Label htmlFor="destination-credential" className="text-xs text-brand-main-300">{provider.field}</Label>
                  <Input
                    id="destination-credential"
                    type="password"
                    autoComplete="new-password"
                    spellCheck={false}
                    value={credential}
                    onChange={(e) => {
                      setCredential(e.target.value)
                      credentialChanged()
                    }}
                    className={INPUT}
                  />
                  <p className="text-xs text-brand-main-400">
                    {provider.hint}{' '}
                    {'setup' in provider && (
                      <a className="underline underline-offset-2" href={provider.setup} target="_blank" rel="noreferrer">Setup guide</a>
                    )}
                  </p>
                </div>
              )}
              {isWebhook && (
                <div className="space-y-1.5">
                  <Label htmlFor="destination-url" className="text-xs text-brand-main-300">Endpoint URL</Label>
                  <Input id="destination-url" type="url" autoComplete="off" spellCheck={false} value={webhookUrl} onChange={(e) => setWebhookUrl(e.target.value)} placeholder="https://hooks.example.com/alerts" className={INPUT} />
                </div>
              )}
              {isEmail && (
                <div className="space-y-1.5">
                  <Label htmlFor="destination-emails" className="text-xs text-brand-main-300">Send to</Label>
                  <EmailAddressInput id="destination-emails" addresses={emails} onChange={setEmails} draft={emailDraft} onDraftChange={setEmailDraft} disabled={saving} />
                </div>
              )}
            </div>

            <div className={SECTION}>
              <Label htmlFor="destination-name" className={HEADING}>Name</Label>
              <Input id="destination-name" value={name} onChange={(e) => setName(e.target.value)} placeholder="Production on-call" className={INPUT} />
            </div>

            <div className={SECTION}>
              <p id="destination-takes" className={HEADING}>What it gets</p>
              <div role="radiogroup" aria-labelledby="destination-takes" className="grid grid-cols-3 gap-1 rounded-md bg-[var(--es-control-bg)] p-0.5 shadow-[inset_0_0_0_0.5px_var(--es-edge)]">
                {MIN_SEVERITY_OPTIONS.map((o) => (
                  <button
                    key={o.value}
                    type="button"
                    role="radio"
                    aria-checked={minSeverity === o.value}
                    onClick={() => setMinSeverity(o.value)}
                    className={cn(
                      'h-7 truncate whitespace-nowrap rounded px-1 text-xs text-brand-main-300 outline-none hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]',
                      minSeverity === o.value && 'bg-[var(--es-press)] font-medium text-brand-main-50 shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)]',
                    )}
                  >
                    {o.label}
                  </button>
                ))}
              </div>
            </div>

            <fieldset className={SECTION}>
              <legend className={cn(HEADING, 'float-left mb-2 w-full')}>Which rules send here</legend>
              <div className="clear-both space-y-2.5">
                {choices.unrouted.length > 0 && (
                  <RuleOption
                    value="unrouted"
                    checked={effectiveChoice === 'unrouted'}
                    onSelect={setChoice}
                    label={choices.unrouted.length === 1 ? 'The rule that reaches nobody' : `The ${choices.unrouted.length} rules that reach nobody`}
                    detail={<span data-ph-mask="">{joinNames(choices.unrouted.map((r) => r.name), 4)}</span>}
                  />
                )}
                {choices.all.length > 0 && (
                  <RuleOption
                    value="all"
                    checked={effectiveChoice === 'all'}
                    onSelect={setChoice}
                    label={choices.all.length === 1 ? 'The 1 rule it would take' : `All ${choices.all.length} rules it would take`}
                    detail={`Every rule at ${minSeverity === AlertSeverity.CRITICAL ? 'critical' : minSeverity === AlertSeverity.WARNING ? 'warning and above' : 'any severity'}, alongside its other destinations`}
                  />
                )}
                <RuleOption value="none" checked={effectiveChoice === 'none'} onSelect={setChoice} label="None yet, I’ll choose in Alerts" />
                <p className="text-xs text-brand-main-400">A destination only gets alerts from rules that send to it.</p>
              </div>
            </fieldset>

            <div className="space-y-2 py-4">
              <p className={HEADING}>Check it</p>
              {draftTestable ? (
                <>
                  <div className="flex items-center gap-2">
                    <Button type="button" size="sm" variant="outline" disabled={tester.isPending} onClick={sendDraftTest}>
                      <Iconify.Icon icon="lucide:zap" aria-hidden className="size-3.5" />
                      {tester.isPending ? 'Sending…' : test && !test.ok ? 'Try again' : 'Send test'}
                    </Button>
                    <span className="text-xs text-brand-main-400">{testEffect(kind)}</span>
                  </div>
                  <TestResultLine result={test} kind={provider.label} />
                  {testFailed && <p className="text-xs text-brand-main-400">Check the {fieldPhrase(provider.field)} and try again. Your choices above are kept.</p>}
                </>
              ) : (
                <p className="text-xs text-brand-main-400">
                  {grant
                    ? 'A Slack channel authorized this way can be tested once the destination is saved.'
                    : native
                      ? `Enter the ${fieldPhrase(provider.field)} to send a test before saving.`
                      : `${provider.label} tests run from the saved destination. Add it first, then send a test.`}
                </p>
              )}
            </div>
          </div>
          <SheetFooter className="flex-row justify-end gap-2 border-t border-[var(--es-edge)] px-4 py-3">
            <Button type="button" variant="ghost" onClick={onClose}>Cancel</Button>
            <Button type="submit" disabled={!ready || saving}>{saving ? 'Adding…' : 'Add destination'}</Button>
          </SheetFooter>
        </form>
      )}
    </>
  )
}

function RuleOption({ value, checked, onSelect, label, detail }: {
  value: RuleChoice
  checked: boolean
  onSelect: (v: RuleChoice) => void
  label: string
  detail?: React.ReactNode
}) {
  return (
    <label className="flex cursor-pointer items-start gap-2.5">
      <input type="radio" name="destination-rules" value={value} checked={checked} onChange={() => onSelect(value)} className="mt-0.5 size-4 accent-[var(--es-primary-bg)]" />
      <span className="min-w-0 text-[13px] text-brand-main-100">
        {label}
        {detail && <span className="block text-xs text-brand-main-400">{detail}</span>}
      </span>
    </label>
  )
}

/** After save: the destination is kept, each rule link reported, failures retried alone. */
function SavedView({ target, ruleIds, results, rules, onResults, onClose }: {
  target: NotificationTarget
  ruleIds: string[]
  results: RuleLinkResult[]
  rules: AlertRule[]
  onResults: (r: RuleLinkResult[]) => void
  onClose: () => void
}) {
  const link = useRuleLinker()
  const [retrying, setRetrying] = useState(false)
  const [test, setTest] = useState<TestResult>()
  const sendTest = useSendTest(target.id, setTest)
  const kind = destinationFor(target.targetType)?.label ?? 'Destination'
  const byId = new Map(rules.map((r) => [r.id, r]))
  const failed = results.filter((r) => !r.ok)
  const connected = results.length - failed.length

  async function retry() {
    setRetrying(true)
    // Each failed rule is read fresh before its write; the rest are untouched.
    const again = await link(failed.map((f) => f.ruleId), target.id, (id) => byId.get(id)?.targetIds)
    const merged = results.map((r) => again.find((a) => a.ruleId === r.ruleId) ?? r)
    onResults(merged)
    setRetrying(false)
  }

  return (
    <>
      <SheetHeader>
        <SheetTitle className="flex items-center gap-2">
          <Iconify.Icon icon={destinationFor(target.targetType)?.icon ?? 'lucide:bell'} aria-hidden className="size-4" />
          <span data-ph-mask="">{target.name}</span>
        </SheetTitle>
        <SheetDescription className="sr-only">The destination is saved. Rules linked to it are listed below.</SheetDescription>
      </SheetHeader>
      <div className="min-h-0 flex-1 overflow-y-auto px-4 pb-8">
        <div className={SECTION}>
          <p className={HEADING}>Destination saved</p>
          <p className="text-xs text-brand-main-400">{kind} · {MIN_SEVERITY_OPTIONS.find((o) => o.value === target.minSeverity)?.label ?? 'Everything'}</p>
        </div>
        {ruleIds.length > 0 ? (
          <div className="border-b border-[var(--es-edge)] py-4">
            <p className={cn(HEADING, 'mb-2')}>
              {connected} of {plural(ruleIds.length, 'rule')} connected
            </p>
            <ul className="divide-y divide-[var(--es-edge)]">
              {results.map((r) => (
                <li key={r.ruleId} className="flex items-start gap-2.5 py-2.5">
                  <Iconify.Icon
                    icon={r.ok ? 'lucide:check' : 'lucide:triangle-alert'}
                    aria-hidden
                    className={cn('mt-0.5 size-4 shrink-0', r.ok ? 'text-success' : 'text-warning')}
                  />
                  <div className="min-w-0 text-[13px]">
                    <p data-ph-mask="" className="text-brand-main-50">{byId.get(r.ruleId)?.name ?? 'Rule'}</p>
                    <p className="text-xs text-brand-main-400">
                      {r.ok
                        ? r.outcome === 'already' ? 'Already sent here' : <>Connected to <span data-ph-mask="">{target.name}</span></>
                        : <>The rule update failed. {cleanErrorMessage(r.error)}</>}
                    </p>
                  </div>
                </li>
              ))}
            </ul>
            {failed.length > 0 && (
              <p className="mt-3 text-xs text-brand-main-400">
                Trying again reads {failed.length === 1 ? 'that rule' : 'those rules'} fresh and only adds this destination. It keeps the saved destination and every rule’s other destinations.
              </p>
            )}
          </div>
        ) : (
          <div className="border-b border-[var(--es-edge)] py-4 text-[13px] text-brand-main-300">
            No rule sends here yet.{' '}
            <Link to="/observability/alerts" search={{ tab: 'rules' } as never} className="text-brand-main-100 underline decoration-dashed underline-offset-4">
              Choose rules in Alerts
            </Link>
          </div>
        )}
        <div className="space-y-2 py-4">
          <p className={HEADING}>Check it</p>
          <div className="flex items-center gap-2">
            <Button type="button" size="sm" variant="outline" disabled={sendTest.pending} onClick={sendTest.send}>
              <Iconify.Icon icon="lucide:zap" aria-hidden className="size-3.5" />
              {sendTest.pending ? 'Sending…' : 'Send test'}
            </Button>
            <span className="text-xs text-brand-main-400">{testEffect(target.targetType)}</span>
          </div>
          <TestResultLine result={test} kind={kind} />
        </div>
      </div>
      <SheetFooter className="flex-row justify-end gap-2 border-t border-[var(--es-edge)] px-4 py-3">
        <Button type="button" variant={failed.length > 0 ? 'ghost' : 'default'} onClick={onClose}>Done</Button>
        {failed.length > 0 && (
          <Button type="button" variant="outline" disabled={retrying} onClick={() => void retry()}>
            {retrying ? 'Trying again…' : failed.length === 1 ? 'Try the remaining rule again' : `Try the ${failed.length} remaining rules again`}
          </Button>
        )}
      </SheetFooter>
    </>
  )
}
