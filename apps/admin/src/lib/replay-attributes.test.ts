// Session replay records DOM attributes verbatim, even inside masked regions
// (posthog-js has no attribute masking hook). This guard fails when a
// `title`, `aria-label`, `alt` or similar attribute on a DOM element is fed
// by anything other than a string literal, unless it is on the allowlist
// below with a reason. Customer content (commands, prompts, errors, values,
// file names, search terms, URLs, user-chosen names) belongs in visible text
// or a Tooltip, both of which the replay mask covers. See replay-privacy.ts.
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative } from 'node:path'
import ts from 'typescript'
import { describe, expect, it } from 'vitest'
import { isStaticExpression, scanSource, type AttributeFinding } from './replay-attribute-scan'

type Allowed = { file: string; attribute: string; expression: string; reason: string }

const PRODUCT_LABEL = 'label from code constants'
const NUMBERS = 'numbers and product text only'
const PROVIDER = 'provider id from the model catalog'

const ALLOWED: Allowed[] = [
  { file: 'components/hosting/bucket-uploads.tsx', attribute: 'aria-label', expression: "'File name ' + (i + 1)", reason: NUMBERS },
  { file: 'components/hosting/hosting-app.tsx', attribute: 'title', expression: '!detail.edit ? ownerOnly : undefined', reason: PRODUCT_LABEL },
  { file: 'components/hosting/service-settings.tsx', attribute: 'title', expression: '!allowed ? ownerOnly : undefined', reason: PRODUCT_LABEL },
  { file: 'components/hosting/service-settings.tsx', attribute: 'title', expression: "!edit ? ownerOnly : !available ? 'Requires a managed release' : undefined", reason: PRODUCT_LABEL },
  { file: 'components/layout/shell/sidebar.tsx', attribute: 'aria-label', expression: 'name || undefined', reason: 'fixed group headings from hostingGroups' },
  { file: 'components/layout/shell/sidebar.tsx', attribute: 'title', expression: "label + ' for this instance'", reason: 'fixed instance tool names from hostingGroups' },
  { file: 'components/deployments/sandbox/deployments/database-controls.tsx', attribute: 'aria-label', expression: 'engines[engine].name', reason: 'fixed engine names Postgres and Redis' },
  { file: 'components/deployments/sandbox/deployments/database-services.tsx', attribute: 'title', expression: 'new Date(purge).toLocaleString()', reason: 'retention deadline timestamp' },
  { file: 'routes/storage/overview.tsx', attribute: 'aria-label', expression: 'label', reason: 'loading label supplied as a literal' },
  { file: 'ui/loading-table.tsx', attribute: 'aria-label', expression: 'label', reason: 'loading label supplied as a literal' },
  { file: 'components/deployments/agents/identity-editor.tsx', attribute: 'aria-label', expression: 'activeFileMeta?.label', reason: 'one of the four built-in IDENTITY_FILES labels' },
  { file: 'components/deployments/functions/function-code.tsx', attribute: 'aria-label', expression: 'label', reason: 'Code or Inputs as JSON Schema. JSON parameters use a visible label instead' },
  { file: 'components/deployments-pages/parts.tsx', attribute: 'aria-label', expression: 'title', reason: 'feature titles (Logs, Metrics, Activity, Usage, Setup) from code constants' },
  { file: 'components/deployments-pages/parts.tsx', attribute: 'aria-label', expression: '`Open ${title} in full`', reason: 'feature titles from code constants' },
  { file: 'components/deployments/sandbox/automations-view.tsx', attribute: 'aria-label', expression: 'title', reason: 'Cron jobs or Webhooks from KINDS' },
  { file: 'components/deployments/sandbox/create-page.tsx', attribute: 'aria-label', expression: '`${action} ${label.toLowerCase()}`', reason: 'built-in form action and field name' },
  { file: 'components/deployments/sandbox/create-rows.tsx', attribute: 'aria-label', expression: 'label', reason: 'image, size, network and other form labels supplied as literals' },
  { file: 'components/deployments/sandbox/create-rows.tsx', attribute: 'aria-label', expression: '`Remove mount ${index + 1}`', reason: NUMBERS },
  { file: 'components/deployments/sandbox/network-chart.tsx', attribute: 'title', expression: 'label(p)', reason: 'bucket times and numeric transfer rates' },
  { file: 'components/deployments/sandbox/network-chart.tsx', attribute: 'aria-label', expression: 'label(p)', reason: 'bucket times and numeric transfer rates' },
  { file: 'components/deployments/sandbox/network-view.tsx', attribute: 'aria-label', expression: 'title', reason: 'traffic section heading supplied as a literal' },
  { file: 'components/deployments/sandbox/network-view.tsx', attribute: 'title', expression: '`First seen ${new Date(row.firstSeen).toLocaleString()}`', reason: 'timestamp' },
  { file: 'components/layout/shell/deployments-counts.tsx', attribute: 'title', expression: '`${count.n} need you`', reason: NUMBERS },
  { file: 'components/deployments-live/deployments-live.tsx', attribute: 'aria-label', expression: 'title', reason: PRODUCT_LABEL },
  { file: 'components/deployments/sandbox/console-status-line.tsx', attribute: 'title', expression: 'LOCALHOST_PREVIEW_HINT', reason: 'constant localhost preview explanation' },
  { file: 'components/deployments/sandbox/server-preview.tsx', attribute: 'title', expression: 'LOCALHOST_PREVIEW_HINT', reason: 'constant localhost preview explanation' },
  { file: 'components/deployments/sandbox/ports-tab.tsx', attribute: 'title', expression: 'LOCALHOST_PREVIEW_HINT', reason: 'constant localhost preview explanation' },
  { file: 'components/deployments/sandbox/ports-tab.tsx', attribute: 'title', expression: 'isLocalOnly(dp.address) ? LOCALHOST_PREVIEW_HINT : undefined', reason: 'constant localhost preview explanation' },
  { file: 'components/deployments/sandbox/ports-tab.tsx', attribute: 'aria-label', expression: '`Port ${p.port}`', reason: NUMBERS },
  { file: 'components/deployments/sandbox/ports-tab.tsx', attribute: 'aria-label', expression: '`Copy URL for port ${p.port}`', reason: NUMBERS },
  { file: 'components/deployments/sandbox/ports-tab.tsx', attribute: 'aria-label', expression: '`Open preview for port ${p.port}`', reason: NUMBERS },
  { file: 'components/deployments/sandbox/ports-tab.tsx', attribute: 'aria-label', expression: '`Copy a signed link for port ${p.port}`', reason: NUMBERS },
  { file: 'components/deployments/sandbox/ports-tab.tsx', attribute: 'aria-label', expression: '`Close port ${p.port}`', reason: NUMBERS },
  { file: 'components/deployments/sandbox/ports-tab.tsx', attribute: 'aria-label', expression: '`Port ${dp.port}, not exposed`', reason: NUMBERS },
  { file: 'components/deployments/sandbox/ports-tab.tsx', attribute: 'aria-label', expression: '`Open preview for port ${dp.port}`', reason: NUMBERS },
  { file: 'components/deployments/sandbox/recovery-tab.tsx', attribute: 'title', expression: 'point.id', reason: 'generated recovery point id' },
  { file: 'components/deployments/sandbox/sandbox-actions.tsx', attribute: 'aria-label', expression: '`${verb} sandbox`', reason: 'built-in action chosen by observed phase' },
  { file: 'components/deployments/sandbox/settings-page.tsx', attribute: 'title', expression: 'exactTime(instance.createdAt)', reason: 'timestamp' },
  { file: 'components/deployments/sandbox/ssh-access.tsx', attribute: 'title', expression: 'label', reason: 'static copy control label, separate from the SSH token and command' },
  { file: 'components/deployments/sandbox/ssh-access.tsx', attribute: 'aria-label', expression: 'label', reason: 'static copy control label, separate from the SSH token and command' },
  { file: 'components/deployments/studio/canvas/canvas-controls.tsx', attribute: 'aria-label', expression: 'title', reason: 'control label supplied as a literal' },
  { file: 'components/gateway/bots/bot-setup.tsx', attribute: 'aria-label', expression: 'ariaLabel ?? label', reason: 'heading from the built-in setup catalog' },
  { file: 'components/gateway/bots/bots-panel.tsx', attribute: 'title', expression: 'calls > 0 && breakdown ? breakdown : undefined', reason: 'numeric call counts and fixed names from SURFACE_INFO' },
  { file: 'components/gateway/bots/connect-bot-sheet.tsx', attribute: 'title', expression: 'option.description', reason: 'static bot catalog description' },
  { file: 'components/gateway/interop/copy-field.tsx', attribute: 'aria-label', expression: 'ariaLabel', reason: 'built-in copy action or field label from the static bot catalog' },
  { file: 'components/gateway/mcp/instance-mcp-tools.tsx', attribute: 'aria-label', expression: '`${tool.name} call and schema`', reason: 'built-in tool identifier from the instance handler registry' },
  { file: 'components/home/home-layout.tsx', attribute: 'aria-label', expression: 'title', reason: 'HomeSection headings are Agents and Recent sessions' },
  { file: 'components/layout/shell/floating-panel.tsx', attribute: 'aria-label', expression: 'label', reason: 'panel action and resource type, such as trace or log' },
  { file: 'components/layout/shell/floating-panel.tsx', attribute: 'aria-label', expression: '`${item} navigation`', reason: 'panel action and resource type, such as trace or log' },
  { file: 'components/layout/shell/floating-panel.tsx', attribute: 'aria-label', expression: '`Previous ${item}`', reason: 'panel action and resource type, such as trace or log' },
  { file: 'components/layout/shell/floating-panel.tsx', attribute: 'aria-label', expression: '`Next ${item}`', reason: 'panel action and resource type, such as trace or log' },
  { file: 'components/layout/shell/sidebar-resizer.tsx', attribute: 'aria-valuetext', expression: "collapsed ? 'Collapsed' : `${width} pixels`", reason: NUMBERS },
  { file: 'components/logs/log-detail-sheet.tsx', attribute: 'aria-label', expression: 'label', reason: 'copy action for a fixed message role or log field label' },
  { file: 'components/traces/trace-grid.tsx', attribute: 'title', expression: 'kind.label', reason: 'category label from the static trace kind map' },
  { file: 'components/traces/trace-grid.tsx', attribute: 'title', expression: 'llm !== undefined ? `${fmtDuration(llm)} in model calls` : undefined', reason: NUMBERS },
  { file: 'components/onboarding/map/map-shell.tsx', attribute: 'aria-label', expression: '`${nLit} of ${total} steps lit`', reason: 'numeric progress counts and product text only' },
  { file: 'components/onboarding/map/rail.tsx', attribute: 'aria-label', expression: 'label', reason: 'static track name or coding-agent kit label' },
  { file: 'components/onboarding/map/step-actions.tsx', attribute: 'href', expression: '`/deployments/sandboxes/${encodeURIComponent(sandbox.id)}`', reason: 'same-origin sandbox path with a generated resource id only' },
  { file: 'components/observability/alerts/destination-sheet.tsx', attribute: 'href', expression: 'provider.setup', reason: 'provider documentation URL from the static alert destination catalog' },
  { file: 'components/settings/integrations/add-destination-panel.tsx', attribute: 'href', expression: 'provider.setup', reason: 'provider documentation URL from the static alert destination catalog' },
  { file: 'components/providers/model-picker.tsx', attribute: 'alt', expression: 'provider', reason: PROVIDER },
  { file: 'components/gateway/config/load-balancer-form.tsx', attribute: 'alt', expression: 'provider', reason: PROVIDER },
  { file: 'components/providers/provider-icon.tsx', attribute: 'alt', expression: '`${providerName} logo`', reason: PROVIDER },
  { file: 'components/traces/trace-sheet-skeleton.tsx', attribute: 'aria-label', expression: 'label', reason: 'loading label; every caller passes a literal' },
  { file: 'components/traces/trace-token-breakdown.tsx', attribute: 'title', expression: '`${part.label} · ${formatTokens(part.tokens)}`', reason: NUMBERS },
  { file: 'components/playground/run-grid.tsx', attribute: 'title', expression: '`${categoryLabels[config.category]} · ${formatTraceDuration(row.durationNs)}`', reason: NUMBERS },
  { file: 'components/layout/shell/sidebar.tsx', attribute: 'href', expression: 'href', reason: 'outside links from code constants (pricing, docs)' },
  { file: 'components/layout/shell/console-shell.tsx', attribute: 'href', expression: 'tab.externalHref', reason: 'the Cloud billing URL, built from the cloud console base and org slug' },
  { file: 'components/layout/shell/sidebar.tsx', attribute: 'href', expression: 'action.href', reason: 'assistant actions link to code constants (pricing)' },
  { file: 'components/layout/sidebar/help-menu.tsx', attribute: 'title', expression: 'info?.commit || undefined', reason: 'gateway build commit' },
  { file: 'components/catalog/catalog-update-banner.tsx', attribute: 'aria-label', expression: '`Dismiss model catalog ${latest.version} notification`', reason: 'catalog version' },
  { file: 'components/brand/everstack-logo.tsx', attribute: 'aria-label', expression: 'label || undefined', reason: PRODUCT_LABEL },
  { file: 'components/logs/logs-console.tsx', attribute: 'title', expression: 'def.label', reason: PRODUCT_LABEL },
  { file: 'components/gateway/config/deployment-time-badge.tsx', attribute: 'title', expression: 'reason', reason: 'product explanation; default and callers are literals' },
  { file: 'components/deployments/studio/canvas/agent-node.tsx', attribute: 'aria-label', expression: 'foldLabel', reason: 'Show or hide connected cards, two literal labels' },
  { file: 'components/deployments/studio/canvas/agent-node.tsx', attribute: 'title', expression: 'foldLabel', reason: 'Show or hide connected cards, two literal labels' },
  { file: 'components/deployments/studio/canvas/agent-node.tsx', attribute: 'aria-label', expression: 'action', reason: 'built-in connection verb and port label' },
  { file: 'components/deployments/studio/canvas/agent-node.tsx', attribute: 'title', expression: 'tip', reason: 'built-in connection label and number of resources' },
  { file: 'components/deployments/studio/canvas/node-face.tsx', attribute: 'title', expression: 'label', reason: 'pin and execution status with elapsed time' },
  { file: 'components/deployments/studio/canvas/node-face.tsx', attribute: 'aria-label', expression: 'label', reason: 'pin and execution status with elapsed time' },
  { file: 'components/deployments/studio/config-panel/config-forms/data-config.tsx', attribute: 'aria-label', expression: "'Branch ' + (i + 1)", reason: 'branch number' },
  { file: 'components/deployments/studio/chat/browser-run-panel.tsx', attribute: 'alt', expression: "`Browser snapshot ${selectedSnapshot?.sequence ?? ''}`", reason: 'sequence number' },
  { file: 'components/deployments/studio/canvas/canvas-controls.tsx', attribute: 'title', expression: 'title', reason: 'control label; callers pass literals' },
  { file: 'components/deployments/agents/mcp-tab-content.tsx', attribute: 'title', expression: 'label', reason: 'health status label' },
  { file: 'components/deployments/agents/session-timeline.tsx', attribute: 'aria-label', expression: '`Context window ${pct.toFixed(0)}% used`', reason: NUMBERS },
  { file: 'components/deployments/agents/agent-form.tsx', attribute: 'title', expression: 'c.label', reason: 'colour name from AGENT_COLORS' },
  { file: 'components/deployments/agents/agent-list.tsx', attribute: 'title', expression: 'formatTimestamp(agent.createdAt)', reason: 'creation time' },
  { file: 'components/deployments/agents/sessions-list.tsx', attribute: 'title', expression: 'formatTimestamp(at)', reason: 'creation time' },
  { file: 'components/deployments/agents/agent-deployments-tab.tsx', attribute: 'title', expression: 'formatTimestamp(dep.createdAt)', reason: 'creation time' },
  { file: 'components/deployments/studio/list/workflows-table.tsx', attribute: 'title', expression: 'formatTimestamp(at)', reason: 'last change time' },
  { file: 'components/deployments/agents/deployment-detail-sheet.tsx', attribute: 'title', expression: 'label', reason: 'copy button label; callers pass literals' },
  { file: 'components/deployments/agents/chat-presentation.tsx', attribute: 'aria-label', expression: 'placeholder', reason: 'composer placeholder; callers pass literals' },
  { file: 'components/deployments/sandbox/volumes-tab.tsx', attribute: 'title', expression: 'vol.id', reason: 'generated volume id' },
  { file: 'components/deployments/sandbox/shell-tab-strip.tsx', attribute: 'title', expression: '`${label} · ${row.id}`', reason: '"Shell N" and generated session id' },
  { file: 'components/deployments/sandbox/shell-tab-strip.tsx', attribute: 'title', expression: '`${row.attached_clients} attached`', reason: NUMBERS },
  { file: 'components/deployments/sandbox/sandboxes-list.tsx', attribute: 'title', expression: 'stops.title || undefined', reason: 'timestamp' },
  { file: 'components/deployments/sandbox/logs-tab.tsx', attribute: 'title', expression: 'row.rawTime', reason: 'timestamp' },
  { file: 'components/common/esql-autocomplete.tsx', attribute: 'href', expression: 'docsHref', reason: 'docs URL constant; the one caller passes SEARCH_DOCS_URL' },
  { file: 'components/deployments/sandbox/empty-start.tsx', attribute: 'aria-label', expression: 'name', reason: 'value name; callers pass literals (Image, Size, CPU, Memory, Network)' },
  { file: 'components/deployments/sandbox/status-line.tsx', attribute: 'aria-label', expression: 'label', reason: 'status line name; callers pass literals (Console status, Sandbox status, Sandboxes summary)' },
  { file: 'components/evaluations/live-rule-editor.tsx', attribute: 'label', expression: 'saveLabel', reason: PRODUCT_LABEL },
  { file: 'routes/observability/saved-queries.tsx', attribute: 'aria-label', expression: 'label', reason: 'icon button label; callers pass literals' },
  { file: 'routes/observability/saved-queries.tsx', attribute: 'title', expression: 'label', reason: 'icon button label; callers pass literals' },
  { file: 'components/observability/issues/issue-timeline.tsx', attribute: 'title', expression: 'at.abs', reason: 'timestamp' },
  { file: 'components/layout/shell/page-views.tsx', attribute: 'aria-label', expression: 'label', reason: 'tab list name; every caller passes a literal (Status, Metrics views, Alerts views)' },
  { file: 'components/layout/shell/toolbar-controls.tsx', attribute: 'aria-label', expression: 'label', reason: 'icon button, overflow menu and search names; callers pass literals' },
  { file: 'components/layout/shell/row-menu.tsx', attribute: 'aria-label', expression: 'label', reason: 'row menu name; callers pass literals (Rule actions, Alert actions, Target actions, Bot actions)' },
  { file: 'components/evaluations/score-config-editor.tsx', attribute: 'title', expression: 'metric.description || undefined', reason: 'template description from the built-in metric catalog, separate from the editable draft' },
  { file: 'components/playground/message-composer.tsx', attribute: 'aria-label', expression: 'label', reason: 'one of three fixed role labels, never the message text' },
  // Shell controls' `label` props (rendered as aria-label) fed by product text.
  { file: 'components/evaluations/score-config-editor.tsx', attribute: 'label', expression: 'saveLabel', reason: PRODUCT_LABEL },
  { file: 'components/layout/topbar/action-components/button-action.tsx', attribute: 'label', expression: 'action.label', reason: PRODUCT_LABEL },
  // Links: same-origin paths, ids and product URLs only. Anything built from
  // customer data is wrapped in replayBlock instead.
  { file: 'routes/deployments/sandboxes/index.tsx', attribute: 'href', expression: 'SANDBOX_DOCS_URL', reason: 'docs URL constant' },
  { file: 'components/ee/feature-gate-banner.tsx', attribute: 'href', expression: 'upgradeUrl', reason: 'plan upgrade URL from the feature gate response' },
  { file: 'components/layout/sidebar/help-menu.tsx', attribute: 'href', expression: 'link.href', reason: 'help link constants' },
  { file: 'routes/evaluations/datasets_.$datasetId.tsx', attribute: 'href', expression: 'selectedExample.docsUrl', reason: 'docs URL constants' },
  { file: 'routes/evaluations/runs.tsx', attribute: 'href', expression: 'EVAL_RUNS_DOCS_URL', reason: 'docs URL constant' },
  // Placeholders: replay masks what is typed, not the hint.
  { file: 'components/common/esql-autocomplete.tsx', attribute: 'placeholder', expression: "placeholder ?? 'Filter: type @ for fields, or any text'", reason: 'product hint; dialects pass literals' },
  { file: 'components/common/esql-filter-bar.tsx', attribute: 'placeholder', expression: "chips.length === 0 ? emptyHint : row ? 'Add a filter…' : ''", reason: 'product hint; emptyHint is a literal or names a fixed resource type' },
  { file: 'components/common/tagged-search-input.tsx', attribute: 'placeholder', expression: "pills.length === 0 ? placeholder : ''", reason: 'search hint; callers pass literals' },
  { file: 'components/deployments/agents/chat-presentation.tsx', attribute: 'placeholder', expression: 'placeholder', reason: 'composer placeholder; callers pass literals' },
  { file: 'components/deployments/agents/identity-editor.tsx', attribute: 'placeholder', expression: 'activeFileMeta?.placeholder', reason: 'example text from the static file list' },
  { file: 'components/deployments/functions/function-code.tsx', attribute: 'placeholder', expression: 'placeholder', reason: 'callers pass literals, or wrap the editor in replayBlock (try-it.tsx)' },
  { file: 'components/deployments/sandbox/create-rows.tsx', attribute: 'placeholder', expression: 'placeholder', reason: 'example value; callers pass literals' },
  { file: 'components/deployments/studio/config-panel/fields.tsx', attribute: 'placeholder', expression: 'placeholder', reason: 'example value; callers pass literals' },
  { file: 'components/evaluations/builtin-settings.tsx', attribute: 'placeholder', expression: 'hint', reason: 'example value from the static FIELDS map' },
  { file: 'components/evaluations/live-rule-editor.tsx', attribute: 'placeholder', expression: 'placeholder', reason: 'filter hint; callers pass literals' },
  { file: 'components/evaluations/mustache-textarea.tsx', attribute: 'placeholder', expression: 'placeholder', reason: 'example template; callers pass literals' },
  { file: 'components/evaluations/score-config-editor.tsx', attribute: 'placeholder', expression: 'placeholder', reason: 'example value; callers pass literals' },
  { file: 'components/github/repository-picker.tsx', attribute: 'placeholder', expression: 'placeholder', reason: 'example address; callers pass literals' },
  { file: 'components/layout/shell/toolbar-controls.tsx', attribute: 'placeholder', expression: 'placeholder', reason: 'search hint; callers pass literals' },
  { file: 'components/observability/alerts/destination-sheet.tsx', attribute: 'placeholder', expression: "mode === 'edit' ? 'Leave blank to keep current credential' : provider.field", reason: 'field name from the static alert destination catalog' },
  { file: 'components/onboarding/add-key-card.tsx', attribute: 'placeholder', expression: 'active.placeholder', reason: 'key shape from the static provider list' },
  { file: 'components/playground/message-composer.tsx', attribute: 'placeholder', expression: 'placeholders[message.role]', reason: 'one of three fixed role hints' },
  { file: 'components/playground/run-grid.tsx', attribute: 'placeholder', expression: 'placeholder', reason: 'field hint; callers pass literals' },
  { file: 'components/providers/configure-provider-dialog.tsx', attribute: 'placeholder', expression: "catalog?.baseUrl || 'https://api.example.com/v1'", reason: 'default provider address from the model catalog' },
  { file: 'components/providers/parameter-control.tsx', attribute: 'placeholder', expression: 'fallbackLabel', reason: 'Provider default or Catalog default, literals in the callers' },
  { file: 'components/traces/scores-panel.tsx', attribute: 'placeholder', expression: 'numericPlaceholder', reason: 'the number range of a score' },
  { file: 'components/traces/trace-setup.tsx', attribute: 'placeholder', expression: 'meta.hint', reason: 'example value from the static SOURCES list' },
  { file: 'routes/deployments/agents/$agentId/settings.tsx', attribute: 'placeholder', expression: 'placeholder', reason: 'example value; callers pass literals' },
]

const SRC = join(__dirname, '..')

function sourceFiles(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name)
    if (statSync(path).isDirectory()) return sourceFiles(path)
    return name.endsWith('.tsx') && !name.endsWith('.test.tsx') ? [path] : []
  })
}

const key = (f: { file: string; attribute: string; expression: string }) => `${f.file} ${f.attribute}={${f.expression}}`

describe('recorded DOM attributes carry no customer content', () => {
  const findings: AttributeFinding[] = sourceFiles(SRC).flatMap((path) =>
    scanSource(relative(SRC, path), readFileSync(path, 'utf8')),
  )
  const allowed = new Set(ALLOWED.map(key))

  it('every dynamic title/aria-label/alt/placeholder on a DOM element is reviewed', () => {
    const unreviewed = findings.filter((f) => !allowed.has(key(f))).map((f) => `${f.file}:${f.line} ${f.attribute}={${f.expression}}`)
    expect(
      unreviewed,
      'Move customer content into visible text or a Tooltip, or add a reviewed allowlist entry',
    ).toEqual([])
  })

  it('has no stale allowlist entries', () => {
    const present = new Set(findings.map(key))
    expect(ALLOWED.filter((a) => !present.has(key(a))).map(key)).toEqual([])
  })

  it('still flags the attributes the privacy review found', () => {
    const scan = (code: string) => scanSource('x.tsx', code)
    expect(scan('<td title={cron.command}>{cron.command}</td>')).toHaveLength(1)
    expect(scan('<span aria-label={seg.value} />')).toHaveLength(1)
    expect(scan('<Button title={nodeEvt.error} />')).toHaveLength(1)
    expect(scan('<div title={copied ? "Copied" : "Copy"} aria-label="Copy" />')).toHaveLength(0)
    expect(scan('<input placeholder={`Search ${project.name} lines`} />')).toHaveLength(1)
    expect(scan('<input placeholder="Search lines" />')).toHaveLength(0)
    // A component prop rendered as visible text is covered by the text mask.
    expect(scan('<SectionHeader title={view.name} />')).toHaveLength(0)
    // Links built from data must be blocked in replay or reviewed.
    expect(scan('<a href={p.url}>open</a>')).toHaveLength(1)
    expect(scan('<a {...replayBlock} href={p.url}>open</a>')).toHaveLength(0)
    expect(scan('<a data-ph-block="" href={p.url}>open</a>')).toHaveLength(0)
    expect(scan('<a href="/docs">docs</a>')).toHaveLength(0)
    // Shell controls render their `label` prop as aria-label.
    expect(scan('<QuietIconButton label={`Edit ${a.name}`} icon={null} />')).toHaveLength(1)
    expect(scan('<RowMenu label={`Actions for ${row.name}`} />')).toHaveLength(1)
    expect(scan('<PrimaryAction label={name} onClick={go} />')).toHaveLength(1)
    expect(scan('<ToolbarSearch label={q} value="" onChange={f} placeholder="Search" />')).toHaveLength(1)
    expect(scan('<QuietIconButton title={err} label="Retry" icon={null} />')).toHaveLength(1)
    expect(scan('<RowMenu label="Row actions" />')).toHaveLength(0)
    expect(scan('<FilterMenu label={name} dimensions={[]} />')).toHaveLength(0)
  })

  it('treats only literal-valued expressions as static', () => {
    const expr = (code: string) => {
      const sf = ts.createSourceFile('x.ts', `(${code})`, ts.ScriptTarget.Latest, true)
      return (sf.statements[0] as ts.ExpressionStatement).expression
    }
    expect(isStaticExpression(expr("a ? 'x' : undefined"))).toBe(true)
    expect(isStaticExpression(expr('`Remove ${tag}`'))).toBe(false)
    expect(isStaticExpression(expr("name || 'Untitled'"))).toBe(false)
  })
})
