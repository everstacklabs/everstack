/**
 * What opens under a row of the full create page (create-page.tsx): one
 * small editor per setting. Each takes the form and hands back the next one;
 * none of them sends anything.
 */
import {
  useEffect,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from 'react'
import { Plus, X } from 'lucide-react'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { BranchPicker, RepositoryPicker } from '@/components/github/repository-field'
import type { SandboxMachineProfile } from '@/lib/sandbox-pricing'
import { replayBlock } from '@/lib/replay-privacy'
import { cn } from '@/lib/utils'
import type {
  SandboxCodingAgent,
  SandboxStorageMount,
  SandboxTemplate,
} from '@/server/sandbox'
import { FAINT, META } from './command-box'
import {
  addCidr,
  addLabel,
  agentMemoryWarning,
  applyTemplate,
  bucketWord,
  chooseNetwork,
  clamp,
  CPU_RANGE,
  CUSTOM_IMAGE,
  CUSTOM_SIZE,
  DISK_RANGE,
  emptyMount,
  isLikelyCidr,
  keptWhitelistWords,
  MAX_ALLOW_CIDRS,
  MEMORY_RANGE,
  mountTakesEndpoint,
  networkChoice,
  setAllowCidrs,
  sizeId,
  STORAGE_MOUNT_TYPES,
  TIMEOUT_RANGE,
  findCodingAgent,
  type CreateForm,
  type TtlOption,
} from './create-request'
import { specWords, templateIncludes } from './sandbox-model'
import { PHRASE } from './status-line'

const {
  Input,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Switch,
} = ui

export type Change = (next: CreateForm) => void

interface BodyProps {
  form: CreateForm
  onChange: Change
}

// ─── Pieces ─────────────────────────────────────────────────────────

const FIELD = 'h-8 text-[13px]'

/** One of a few choices, with a line about it and room for what it needs once chosen. */
function Choice({
  on,
  onSelect,
  title,
  detail,
  end,
  children,
}: {
  on: boolean
  onSelect: () => void
  title: ReactNode
  detail?: ReactNode
  /** A figure at the far end: a price. */
  end?: ReactNode
  children?: ReactNode
}) {
  return (
    <div className={cn('rounded-md', on && 'bg-[var(--es-press)] ring-1 ring-inset ring-[var(--es-selected-border)]')}>
      <button
        type="button"
        role="radio"
        aria-checked={on}
        onClick={onSelect}
        className="grid w-full grid-cols-[16px_minmax(0,1fr)_auto] gap-2.5 rounded-md px-2.5 py-2 text-left text-[13.5px] text-brand-main-100 outline-none transition-colors hover:bg-[var(--es-hover)] focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]"
      >
        <span
          aria-hidden
          className={cn(
            'mt-[3px] size-3.5 rounded-full',
            on
              ? 'shadow-[inset_0_0_0_4px_var(--color-brand-main-50)]'
              : 'shadow-[inset_0_0_0_1px_var(--es-edge-strong)]',
          )}
        />
        <span className="min-w-0">
          <span className="block text-brand-main-50">{title}</span>
          {detail && (
            <span className={cn('mt-px block text-[12.5px]', FAINT)}>
              {detail}
            </span>
          )}
        </span>
        {end && (
          <span className={cn('pt-px text-[12.5px] tabular-nums', META)}>
            {end}
          </span>
        )}
      </button>
      {on && children && (
        <div className="pb-2.5 pl-[36px] pr-2.5">{children}</div>
      )}
    </div>
  )
}

const Choices = ({
  label,
  children,
}: {
  label: string
  children: ReactNode
}) => (
  <div role="radiogroup" aria-label={label} className="flex flex-col gap-0.5">
    {children}
  </div>
)

const Hint = ({
  children,
  className,
}: {
  children: ReactNode
  className?: string
}) => (
  <p className={cn('text-[12.5px] leading-[18px]', FAINT, className)}>
    {children}
  </p>
)

function Labelled({
  label,
  children,
  className,
}: {
  label: string
  children: ReactNode
  className?: string
}) {
  return (
    <label className={cn('flex min-w-0 flex-col gap-1', className)}>
      <span className={cn('text-xs', META)}>{label}</span>
      {children}
    </label>
  )
}

/** Things added one at a time, each with a way to take it back. */
function Chips({
  items,
  onRemove,
  label,
}: {
  items: string[]
  onRemove: (item: string) => void
  label: string
}) {
  if (items.length === 0) return null
  return (
    <ul aria-label={label} className="flex flex-wrap gap-1.5">
      {items.map((item) => (
        <li
          key={item}
          className="inline-flex min-h-6 max-w-full items-center gap-1 rounded-sm bg-[var(--es-press)] pl-2 pr-1 font-mono text-[12.5px] text-brand-main-100"
        >
          <span className="min-w-0 wrap-anywhere">{item}</span>
          <button
            type="button"
            onClick={() => onRemove(item)}
            className={cn(
              'grid size-5 shrink-0 place-items-center rounded-sm outline-none hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]',
              FAINT,
            )}
          >
            <span className="sr-only">Remove {item}</span>
            <X aria-hidden className="size-3" />
          </button>
        </li>
      ))}
    </ul>
  )
}

/** A field that adds what is typed on Enter. `add` says whether it took it. */
function AddField({
  label,
  placeholder,
  add,
  disabled,
}: {
  label: string
  placeholder: string
  add: (value: string) => boolean
  disabled?: boolean
}) {
  const [value, setValue] = useState('')
  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key !== 'Enter') return
    event.preventDefault()
    if (add(value)) setValue('')
  }
  return (
    <Input
      aria-label={label}
      value={value}
      disabled={disabled}
      onChange={(event) => setValue(event.target.value)}
      onKeyDown={onKeyDown}
      onBlur={() => {
        if (value.trim() && add(value)) setValue('')
      }}
      placeholder={placeholder}
      className={cn(FIELD, 'max-w-[15rem]')}
    />
  )
}

/**
 * A number that can be typed freely: the form takes it as soon as it is in
 * range, and what is left in the field snaps into range when focus leaves.
 */
function NumberField({
  label,
  value,
  range,
  onChange,
  className,
}: {
  label: string
  value: number
  range: { min: number; max: number; step?: number }
  onChange: (value: number) => void
  className?: string
}) {
  const [draft, setDraft] = useState(String(value))
  useEffect(() => setDraft(String(value)), [value])
  return (
    <Labelled label={label} className={className}>
      <Input
        type="number"
        inputMode="decimal"
        value={draft}
        min={range.min}
        max={range.max}
        step={range.step}
        onChange={(event) => {
          setDraft(event.target.value)
          const typed = Number(event.target.value)
          if (
            event.target.value.trim() &&
            typed >= range.min &&
            typed <= range.max
          )
            onChange(typed)
        }}
        onBlur={() => {
          const settled = clamp(Number(draft), range.min, range.max)
          setDraft(String(settled))
          if (settled !== value) onChange(settled)
        }}
        className={FIELD}
      />
    </Labelled>
  )
}

// ─── Left column ────────────────────────────────────────────────────

export function NameBody({
  form,
  onChange,
  onDone,
}: BodyProps & { onDone: () => void }) {
  return (
    <div className="flex flex-col gap-2 p-2">
      <Input
        aria-label="Name"
        autoFocus
        value={form.name}
        onChange={(event) => onChange({ ...form, name: event.target.value })}
        onKeyDown={(event) => event.key === 'Enter' && onDone()}
        placeholder="Left empty, the gateway names it"
        className={cn(FIELD, 'font-mono')}
      />
      <Hint>What it is called in the list, and in evs sandbox ssh.</Hint>
    </div>
  )
}

export function ImageBody({
  form,
  onChange,
  templates,
  managedCloud,
}: BodyProps & { templates: SandboxTemplate[]; managedCloud: boolean }) {
  const custom = form.image === CUSTOM_IMAGE
  return (
    <Choices label="Image">
      {templates.map((template) => (
        <Choice
          key={template.id}
          on={form.image === template.id || form.image === template.slug}
          onSelect={() => onChange(applyTemplate(form, template, managedCloud))}
          title={template.name}
          detail={templateIncludes(template.slug) || template.description}
        />
      ))}
      <Choice
        on={custom}
        onSelect={() => onChange({ ...form, image: CUSTOM_IMAGE })}
        title="Custom image"
        detail="any image the gateway can pull"
      >
        <Input
          aria-label="Image"
          autoFocus
          value={form.customImage}
          onChange={(event) =>
            onChange({ ...form, customImage: event.target.value })
          }
          placeholder="e.g. ubuntu:22.04"
          className={cn(FIELD, 'font-mono')}
        />
      </Choice>
    </Choices>
  )
}

/** Text with `code` in backticks, the code set in mono. */
export function Coded({ text }: { text: string }) {
  return (
    <>
      {text.split('`').map((piece, index) =>
        index % 2 === 1 ? (
          <span key={index} className="font-mono">
            {piece}
          </span>
        ) : (
          piece
        ),
      )}
    </>
  )
}

/**
 * A plain shell, or one of the coding agents every sandbox has installed,
 * started in its first terminal. Signing in happens there, so nothing here
 * asks for a key; the chosen one says how.
 */
export function CodingAgentBody({
  form,
  onChange,
  agents,
}: BodyProps & { agents: SandboxCodingAgent[] }) {
  const short = agentMemoryWarning(
    findCodingAgent(form.codingAgent, agents),
    form.memoryMb,
  )
  return (
    <div className="flex flex-col gap-1 p-0.5">
      {/* Only the list scrolls: the warning and the note below it stay in view. */}
      <div className="max-h-[min(22rem,50vh)] overflow-y-auto">
        <Choices label="Coding agent">
          <Choice
            on={!form.codingAgent}
            onSelect={() => onChange({ ...form, codingAgent: '' })}
            title={
              <span className="flex min-w-0 items-center gap-2">
                <span aria-hidden className="size-3.5 shrink-0" />
                None
              </span>
            }
            end="plain shell"
          />
          {agents.map((agent) => (
            <Choice
              key={agent.id}
              on={form.codingAgent === agent.id}
              onSelect={() => onChange({ ...form, codingAgent: agent.id })}
              title={
                <span className="flex min-w-0 items-center gap-2">
                  <span
                    aria-hidden
                    className="grid size-3.5 shrink-0 place-items-center"
                  >
                    {agent.icon && (
                      <Iconify.Icon icon={agent.icon} className="size-3.5" />
                    )}
                  </span>
                  <span className="truncate">{agent.name}</span>
                </span>
              }
              end={
                agent.vendor && agent.vendor !== agent.name
                  ? agent.vendor
                  : undefined
              }
            >
              {agent.loginHint && (
                <Hint>
                  <Coded text={agent.loginHint} />
                </Hint>
              )}
            </Choice>
          ))}
        </Choices>
      </div>
      <div className="flex flex-col gap-1 border-t border-[var(--es-edge)] px-2.5 pb-1.5 pt-2">
        {/* Not Hint: its faint colour has a light-theme variant that would win over the warning. */}
        {short && (
          <p className="text-[12.5px] leading-[18px] text-warning">{short}</p>
        )}
        <Hint>
          Starts in the first terminal tab. All of them are installed either
          way.
        </Hint>
      </div>
    </div>
  )
}

export function SizeBody({
  form,
  onChange,
  profiles,
  managedCloud,
  listed,
  price,
}: BodyProps & {
  /** The sizes this plan may start. */
  profiles: SandboxMachineProfile[]
  managedCloud: boolean
  /** The sizes are the gateway's own list for this plan, not a stand-in for it. */
  listed: boolean
  /** What a size costs an hour, in words; '' when there is nothing to say. */
  price: (size: SandboxMachineProfile) => string
}) {
  const current = sizeId(form, profiles)
  const custom = current === CUSTOM_SIZE
  return (
    <div className="flex flex-col gap-1">
      <Choices label="Size">
        {profiles.map((profile) => (
          <Choice
            key={profile.id}
            on={current === profile.id}
            onSelect={() =>
              onChange({
                ...form,
                cpu: profile.cpu,
                memoryMb: profile.memoryMb,
                diskMb: profile.diskMb,
              })
            }
            title={
              <span className="font-mono text-[12.5px] font-medium">
                {profile.id}
              </span>
            }
            detail={specWords(profile, true)}
            end={price(profile) && `${price(profile)}/h`}
          />
        ))}
      </Choices>
      {managedCloud ? (
        <Hint className="px-2.5 pb-1.5 pt-1">
          {custom ? `${specWords(form, true)} is not a size sold here. ` : ''}
          {listed
            ? 'The fixed sizes your plan can start.'
            : "Your plan's sizes could not be loaded, so only the smallest is offered."}{' '}
          Every running second is billed.
        </Hint>
      ) : (
        // Where the gateway takes any size, the three numbers are the size
        // and the names above are shortcuts to common ones.
        <div className="flex flex-col gap-2 border-t border-[var(--es-edge)] px-2.5 pb-2 pt-2.5">
          <Hint>{custom ? 'A size of your own.' : 'Or set your own.'}</Hint>
          <div className="grid grid-cols-3 gap-2">
            <NumberField
              label="CPU"
              value={form.cpu}
              range={CPU_RANGE}
              onChange={(cpu) => onChange({ ...form, cpu })}
            />
            <NumberField
              label="Memory (MB)"
              value={form.memoryMb}
              range={MEMORY_RANGE}
              onChange={(memoryMb) => onChange({ ...form, memoryMb })}
            />
            <NumberField
              label="Disk (MB)"
              value={form.diskMb}
              range={DISK_RANGE}
              onChange={(diskMb) => onChange({ ...form, diskMb })}
            />
          </div>
        </div>
      )}
    </div>
  )
}

/**
 * The open internet or none. A copy of a sandbox that allows only listed
 * hosts gets a third choice, to stay on that mode: it can be left and come
 * back to, but there is no list to edit, because the create call takes none.
 */
export function NetworkBody({
  form,
  onChange,
  sourceName,
}: BodyProps & { sourceName?: string }) {
  const choice = networkChoice(form)
  return (
    <Choices label="Network">
      <Choice
        on={choice === 'allow'}
        onSelect={() => onChange(chooseNetwork(form, 'allow'))}
        title="Full outbound access"
        detail="any host on the internet"
      />
      {(form.keptWhitelist || choice === 'whitelist') && (
        <Choice
          on={choice === 'whitelist'}
          onSelect={() => onChange(chooseNetwork(form, 'whitelist'))}
          title="Allow-listed hosts"
          detail={keptWhitelistWords(form, sourceName, true)}
        />
      )}
      <Choice
        on={choice === 'none'}
        onSelect={() => onChange(chooseNetwork(form, 'none'))}
        title="No internet"
        detail="loopback and DNS only; let a private range through"
      >
        <div className="flex flex-col gap-2">
          <Chips
            label="Private ranges let through"
            items={form.allowCidrs}
            onRemove={(cidr) =>
              onChange(
                setAllowCidrs(
                  form,
                  form.allowCidrs.filter((item) => item !== cidr),
                ),
              )
            }
          />
          <AddField
            label="Add a private range"
            placeholder="Add a range, like 10.0.0.0/8"
            disabled={form.allowCidrs.length >= MAX_ALLOW_CIDRS}
            add={(value) => {
              if (!isLikelyCidr(value)) return false
              const allowCidrs = addCidr(form.allowCidrs, value)
              if (allowCidrs === form.allowCidrs) return false
              onChange(setAllowCidrs(form, allowCidrs))
              return true
            }}
          />
          <Hint>
            Up to {MAX_ALLOW_CIDRS} ranges, as IPv4 CIDR blocks.
            {form.networkBlockAll && form.allowCidrs.length === 0
              ? ' All egress is blocked.'
              : ''}
          </Hint>
        </div>
      </Choice>
    </Choices>
  )
}

/**
 * The repository to clone and its branch. The form keeps `owner/repo` with
 * the installation to clone it with. A typed address, and a public
 * repository on a plan without private ones, are cloned without one.
 */
export function CodeBody({ form, onChange }: BodyProps) {
  const installationId = Number(form.gitInstallationId)
  const usable =
    Number.isFinite(installationId) && installationId > 0 ? installationId : 0
  return (
    <div className="flex flex-col gap-3 p-2">
      <Labelled label="Repository">
        <RepositoryPicker
          value={form.gitRepoUrl}
          installationId={usable}
          onChange={(repo) =>
            onChange({
              ...form,
              gitInstallationId: repo.installationId > 0 ? String(repo.installationId) : '',
              gitRepoUrl: repo.fullName,
              gitBranch: repo.defaultBranch,
            })
          }
          onUrlChange={(url) =>
            onChange({ ...form, gitRepoUrl: url, gitInstallationId: '' })
          }
          onClear={() =>
            onChange({ ...form, gitRepoUrl: '', gitInstallationId: '', gitBranch: '' })
          }
          urlPlaceholder="owner/repo or https://github.com/owner/repo"
          urlHint="A public repository, cloned without your GitHub account."
          missingAccount="Connect it in Settings, Integrations, to pick from your repositories."
        />
      </Labelled>
      {form.gitRepoUrl.trim() && (
        <Labelled label="Branch">
          <BranchPicker
            installationId={usable}
            repo={form.gitRepoUrl}
            value={form.gitBranch}
            onChange={(branch) => onChange({ ...form, gitBranch: branch })}
          />
        </Labelled>
      )}
      <Hint>Cloned into the sandbox when it starts.</Hint>
    </div>
  )
}

export function StorageBody({ form, onChange }: BodyProps) {
  const update = (index: number, patch: Partial<SandboxStorageMount>) =>
    onChange({
      ...form,
      mounts: form.mounts.map((mount, at) =>
        at === index ? { ...mount, ...patch } : mount,
      ),
    })
  return (
    <div className="flex max-h-[min(26rem,60vh)] flex-col gap-3 overflow-y-auto p-2">
      {form.mounts.length === 0 && (
        <Hint>
          Mount an S3, R2, GCS or Azure bucket into the sandbox's files.
        </Hint>
      )}
      {form.mounts.map((mount, index) => (
        <fieldset
          key={index}
          className="flex flex-col gap-2 rounded-md border border-[var(--es-edge)] p-2.5"
        >
          <legend className="sr-only">Mount {index + 1}</legend>
          <div className="flex items-center justify-between">
            <span className={cn('text-xs font-medium', META)}>
              Mount {index + 1}
            </span>
            <button
              type="button"
              aria-label={`Remove mount ${index + 1}`}
              onClick={() =>
                onChange({
                  ...form,
                  mounts: form.mounts.filter((_, at) => at !== index),
                })
              }
              className={cn(
                'grid size-5 place-items-center rounded-sm outline-none hover:text-danger focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]',
                FAINT,
              )}
            >
              <X aria-hidden className="size-3.5" />
            </button>
          </div>
          <div className="grid grid-cols-2 gap-2">
            <Labelled label="Provider">
              <Select
                value={mount.type}
                onValueChange={(type) => update(index, { type })}
              >
                <SelectTrigger
                  aria-label="Provider"
                  className={cn(FIELD, 'w-full')}
                >
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {STORAGE_MOUNT_TYPES.map((type) => (
                    <SelectItem key={type.value} value={type.value}>
                      {type.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Labelled>
            <Labelled label={bucketWord(mount.type)}>
              <Input
                value={mount.bucket}
                onChange={(event) =>
                  update(index, { bucket: event.target.value })
                }
                placeholder="my-bucket"
                className={cn(FIELD, 'font-mono')}
              />
            </Labelled>
            <Labelled label="Mount path">
              <Input
                value={mount.mountPath}
                onChange={(event) =>
                  update(index, { mountPath: event.target.value })
                }
                placeholder="/mnt/data"
                className={cn(FIELD, 'font-mono')}
              />
            </Labelled>
            <Labelled label="Subpath (optional)">
              <Input
                value={mount.subpath ?? ''}
                onChange={(event) =>
                  update(index, { subpath: event.target.value })
                }
                placeholder="prefix/within/bucket"
                className={cn(FIELD, 'font-mono')}
              />
            </Labelled>
            {mountTakesEndpoint(mount.type) && (
              <Labelled label="Endpoint (optional)" className="col-span-2">
                <Input
                  value={mount.endpoint ?? ''}
                  onChange={(event) =>
                    update(index, { endpoint: event.target.value })
                  }
                  placeholder="https://<account>.r2.cloudflarestorage.com"
                  className={cn(FIELD, 'font-mono')}
                />
              </Labelled>
            )}
          </div>
          <label className="flex w-fit items-center gap-2 text-[13px] text-brand-main-200">
            <Switch
              checked={!!mount.readOnly}
              onCheckedChange={(readOnly) => update(index, { readOnly })}
            />
            Read-only
          </label>
          {(!mount.bucket.trim() || !mount.mountPath.trim()) && (
            <Hint>
              Not attached until it has a {bucketWord(mount.type).toLowerCase()}{' '}
              and a mount path.
            </Hint>
          )}
        </fieldset>
      ))}
      <button
        type="button"
        className={cn(
          PHRASE,
          'inline-flex w-fit items-center gap-1 text-[13px]',
        )}
        onClick={() =>
          onChange({ ...form, mounts: [...form.mounts, emptyMount()] })
        }
      >
        <Plus aria-hidden className="size-3.5" />
        Add a mount
      </button>
    </div>
  )
}

// ─── Right column ───────────────────────────────────────────────────

export function TailnetBody({
  form,
  onChange,
  onDone,
}: BodyProps & { onDone: () => void }) {
  return (
    <div {...replayBlock} className="flex flex-col gap-2 p-2">
      <Input
        aria-label="Tailscale auth key"
        type="password"
        autoFocus
        autoComplete="off"
        spellCheck={false}
        value={form.tailscaleAuthKey}
        onChange={(event) =>
          onChange({ ...form, tailscaleAuthKey: event.target.value })
        }
        onKeyDown={(event) => event.key === 'Enter' && onDone()}
        placeholder="tskey-auth-..."
        className={cn(FIELD, 'font-mono')}
      />
      <Hint>
        <a className="underline" href="https://login.tailscale.com/admin/settings/keys" target="_blank" rel="noreferrer">Create a Tailscale auth key</a> for a paid sandbox with internet access.
        Use a scoped, reusable ephemeral key to join on every start. Everstack Cloud stores it encrypted.
        For a single run, join from Settings instead. Enable Tailscale SSH there to get the connection command.
      </Hint>
      {form.tailscaleAuthKey && (
        <button
          type="button"
          className={cn(PHRASE, 'w-fit text-[12.5px] font-normal')}
          onClick={() => onChange({ ...form, tailscaleAuthKey: '' })}
        >
          Remove the key
        </button>
      )}
    </div>
  )
}

export function CommandsBody({ form, onChange }: BodyProps) {
  return (
    <div className="flex flex-col gap-2 p-2">
      <NumberField
        label="Timeout, in seconds"
        value={form.timeoutSeconds}
        range={TIMEOUT_RANGE}
        onChange={(timeoutSeconds) => onChange({ ...form, timeoutSeconds })}
        className="max-w-[10rem]"
      />
      <Hint>
        How long one command may run before it is stopped: 30 seconds to an
        hour.
      </Hint>
    </div>
  )
}

export function LabelsBody({ form, onChange }: BodyProps) {
  const [key, setKey] = useState('')
  const [value, setValue] = useState('')
  const add = () => {
    const labels = addLabel(form.labels, key, value)
    if (labels === form.labels) return
    onChange({ ...form, labels })
    setKey('')
    setValue('')
  }
  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key !== 'Enter') return
    event.preventDefault()
    add()
  }
  return (
    <div className="flex flex-col gap-2 p-2">
      {form.labels.length > 0 && (
        <ul aria-label="Labels" className="flex flex-wrap gap-1.5">
          {form.labels.map((label, index) => (
            <li
              key={`${label.key}:${index}`}
              className="inline-flex min-h-6 max-w-full items-center gap-1 rounded-sm bg-[var(--es-press)] pl-2 pr-1 font-mono text-[12.5px] text-brand-main-100"
            >
              <span className="min-w-0 wrap-anywhere">{label.key}={label.value}</span>
              <button
                type="button"
                onClick={() =>
                  onChange({
                    ...form,
                    labels: form.labels.filter((_, at) => at !== index),
                  })
                }
                className={cn(
                  'grid size-5 shrink-0 place-items-center rounded-sm outline-none hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]',
                  FAINT,
                )}
              >
                <span className="sr-only">Remove {label.key}</span>
                <X aria-hidden className="size-3" />
              </button>
            </li>
          ))}
        </ul>
      )}
      <div className="flex items-center gap-2">
        <Input
          aria-label="Label key"
          autoFocus
          value={key}
          onChange={(event) => setKey(event.target.value)}
          onKeyDown={onKeyDown}
          placeholder="key"
          className={cn(FIELD, 'font-mono')}
        />
        <Input
          aria-label="Label value"
          value={value}
          onChange={(event) => setValue(event.target.value)}
          onKeyDown={onKeyDown}
          placeholder="value"
          className={cn(FIELD, 'font-mono')}
        />
        <button
          type="button"
          disabled={!key.trim()}
          onClick={add}
          className={cn(PHRASE, 'shrink-0 text-[13px]')}
        >
          Add
        </button>
      </div>
      <Hint>Key and value tags, for filtering sandboxes.</Hint>
    </div>
  )
}

export function KeptBody({
  form,
  onChange,
  options,
}: BodyProps & { options: TtlOption[] }) {
  return (
    <Choices label="Kept for">
      {options.map((option) => (
        <Choice
          key={option.value}
          on={form.ttl === option.value}
          onSelect={() => onChange({ ...form, ttl: option.value })}
          title={option.seconds === -1 ? option.label : `${option.label} idle`}
          detail={
            option.seconds === -1
              ? 'kept until you delete it'
              : 'how long it runs with nothing using it before it stops'
          }
        />
      ))}
    </Choices>
  )
}
