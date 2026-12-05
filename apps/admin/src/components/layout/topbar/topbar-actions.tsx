import { useSearch } from '@tanstack/react-router'
import { useState, useCallback, useMemo } from 'react'
import { CreateFunctionDialog } from '@/components/deployments/functions/create-function-dialog'
import { AgentFormDialog } from '@/components/deployments/agents'
import { AddSSHKeyDialog } from '@/components/settings/profile/add-ssh-key-dialog'
import { RegisterMcpServerDialog } from '@/components/gateway/mcp/register-mcp-server-dialog'
import { InviteMemberDialog } from '@/components/settings/team/invite-member-dialog'
import { VoiceProfileSheet } from '@/components/deployments/voice/voice-profile-sheet'
import { TrooperFormSheet } from '@/components/deployments/troopers/trooper-form-sheet'
import { type TopbarAction, type ActionGroup } from './types'
import {
  SearchAction,
  FilterAction,
  ButtonAction,
  CustomAction,
} from './action-components'
import { routeActions } from './routes'
import { useDisplayedPathname } from '../shell/use-displayed-pathname'
import { CatalogSyncSettings } from '@/components/catalog/catalog-sync-settings'
import { cn } from '@everstack/utils/functions/cn'
import { isReplayReadableRoute, replayMask } from '@/lib/replay-privacy'
import { useFeatureSet } from '@/hooks/use-features'
import { FeatureKey } from '@/config/features'
import { usePermissions } from '@/hooks/auth'

/**
 * The page's own actions (search, filters, create buttons) and its title.
 * The shell draws them as a row under the product tabs; `hideTitle` drops
 * the title when the tab already names the page. The route's dialogs stay
 * mounted either way.
 */
export function TopbarActions({
  hideTitle = false,
  rowClassName,
  toolbarRef,
  toolbarClaimed = false,
}: {
  hideTitle?: boolean
  rowClassName?: string
  /** Mounts the PageToolbar slot at the left of the row. */
  toolbarRef?: (node: HTMLElement | null) => void
  /** A page has put its switcher in the slot: draw the row even without actions. */
  toolbarClaimed?: boolean
} = {}) {
  const pathname = useDisplayedPathname()
  const search = useSearch({
    strict: false,
    structuralSharing: false,
  }) as Record<string, unknown>
  const isAgentsRoute = pathname === '/deployments/agents'
  const hasCreateTab = isAgentsRoute && typeof search.createTab === 'string'
  const [isCreateDialogOpen, setIsCreateDialogOpen] = useState(false)
  const featureSet = useFeatureSet()
  const { can } = usePermissions()

  const handleCreateDialogOpenChange = useCallback(
    (open: boolean) => {
      if (isAgentsRoute) {
        const params = new URLSearchParams(window.location.search)
        if (open) {
          if (!params.has('createTab')) params.set('createTab', 'basics')
        } else {
          params.delete('createTab')
        }
        window.history.replaceState(
          null,
          '',
          `${pathname}${params.size > 0 ? `?${params}` : ''}`,
        )
      }
      setIsCreateDialogOpen(open)
    },
    [isAgentsRoute, pathname],
  )

  const handleCreateTabChange = useCallback(
    (tab: string) => {
      const params = new URLSearchParams(window.location.search)
      params.set('createTab', tab)
      window.history.replaceState(null, '', `${pathname}?${params}`)
    },
    [pathname],
  )

  const agentCreateOpen = isAgentsRoute
    ? hasCreateTab || isCreateDialogOpen
    : isCreateDialogOpen

  // Get action groups for current route
  const currentGroups: ActionGroup[] = useMemo(() => {
    // Split pathname into parts (e.g., '/vault/api-keys' => ['/vault', '/api-keys'])
    const pathParts = pathname.split('/')?.filter(Boolean)

    if (pathParts.length === 0) return []

    // Get base route (e.g., '/vault')
    const baseRoute = `/${pathParts[0]}`
    const subRoute =
      pathParts.length > 1 ? `/${pathParts.slice(1).join('/')}` : ''

    // Look up nested route structure
    const baseRouteConfig = routeActions[baseRoute]
    if (!baseRouteConfig) return []

    const normalize = (
      v: ActionGroup | ActionGroup[] | undefined,
    ): ActionGroup[] => (!v ? [] : Array.isArray(v) ? v : [v])

    if (!subRoute) return normalize(baseRouteConfig[''])

    // Exact match first
    if (baseRouteConfig[subRoute]) return normalize(baseRouteConfig[subRoute])

    // Fallback: for dynamic segments like /studio/$workflowId,
    // try matching parent prefixes with wildcard (e.g., /agents/abc123/chat -> /agents/abc123/* -> /agents/*)
    const subParts = subRoute.split('/').filter(Boolean)
    for (let depth = subParts.length - 1; depth >= 1; depth--) {
      const prefix = `/${subParts.slice(0, depth).join('/')}`
      const wildcardKey = `${prefix}/*`
      if (baseRouteConfig[wildcardKey])
        return normalize(baseRouteConfig[wildcardKey])
    }

    if (baseRouteConfig['/*']) return normalize(baseRouteConfig['/*'])

    return []
  }, [pathname])

  const visibleGroups: ActionGroup[] = useMemo(
    () =>
      currentGroups.map((group) => ({
        ...group,
        actions:
          group.actions?.filter(
            (action) =>
              !action.requiredPermission || can(action.requiredPermission),
          ) ?? group.actions,
      })),
    [currentGroups, can],
  )

  // Memoized render function for individual actions
  const renderAction = useCallback(
    (action: TopbarAction) => {
      switch (action.type) {
        case 'search':
          return <SearchAction key={action.key} action={action} />
        case 'filter':
          return <FilterAction key={action.key} action={action} />
        case 'button':
          return (
            <ButtonAction
              key={action.key}
              action={action}
              onDialogOpen={setIsCreateDialogOpen}
            />
          )
        case 'custom':
          return <CustomAction key={action.key} action={action} />
        default:
          return null
      }
    },
    [setIsCreateDialogOpen],
  )

  const actionsOfType = (...types: TopbarAction['type'][]) =>
    visibleGroups
      .flatMap((group) => group?.actions ?? [])
      .filter((action) => types.includes(action.type))
  const title = !hideTitle ? visibleGroups[0]?.title : undefined
  const searchActions = actionsOfType('search', 'filter')
  const buttonActions = actionsOfType('button', 'custom')

  const hasRow =
    toolbarClaimed ||
    visibleGroups.some((g) => (g.actions?.length ?? 0) > 0) ||
    !!title

  return (
    <>
      {hasRow && (
        <div className={cn('flex w-full flex-wrap items-center gap-x-4 gap-y-2 max-md:gap-x-2', rowClassName)}>
          <div className="flex min-w-0 flex-1 items-center gap-4 max-md:contents">
            {title && (
              <div className="flex shrink-0 items-center pt-0.5 text-lg font-semibold text-white light:text-brand-main-50">
                {title}
              </div>
            )}
            {/* The page's own switcher (see PageToolbar) lands here. On a
                phone its tabs give up width first and scroll, so the controls
                keep the line. A row with a search field needs that width, so
                there the controls take a line of their own under the tabs. */}
            {toolbarRef && (
              <div
                ref={toolbarRef}
                // The slot sits outside <main>, which masks page content in
                // session replay; it masks the same way.
                {...(isReplayReadableRoute(pathname) ? {} : replayMask)}
                className="flex min-w-0 max-w-full flex-1 shrink-0 items-center gap-2 overflow-x-auto scrollbar-hide empty:hidden max-md:flex-wrap max-md:gap-y-1 max-md:[&:not(:has(input))>[role=tablist]]:min-w-[45%] max-md:[&:not(:has(input))>[role=tablist]]:flex-1 max-md:[&:not(:has(input))>[role=tablist]]:basis-0"
              />
            )}
            {searchActions.length > 0 && (
              <div className="ml-auto flex shrink-0 items-center gap-3 max-md:order-last max-md:w-full max-md:[&_input]:w-full max-md:[&>*]:flex-1">
                {searchActions.map(renderAction)}
              </div>
            )}
          </div>
          {buttonActions.length > 0 && (
            <div className="flex shrink-0 items-center gap-2 max-md:ml-auto">
              {buttonActions.map(renderAction)}
            </div>
          )}
        </div>
      )}

      {/* Global dialogs */}
      {pathname === '/vault/llm-providers' && <CatalogSyncSettings />}

      {pathname === '/deployments/functions' && (
        <CreateFunctionDialog
          open={isCreateDialogOpen}
          onOpenChange={setIsCreateDialogOpen}
        />
      )}

      {pathname === '/deployments/agents' && (
        <AgentFormDialog
          open={agentCreateOpen}
          onOpenChange={handleCreateDialogOpenChange}
          activeTab={search.createTab as string | undefined}
          onActiveTabChange={handleCreateTabChange}
        />
      )}

      {pathname === '/settings/ssh-keys' && (
        <AddSSHKeyDialog
          open={isCreateDialogOpen}
          onOpenChange={setIsCreateDialogOpen}
        />
      )}

      {pathname === '/gateway/mcp' && (
        <RegisterMcpServerDialog
          open={isCreateDialogOpen}
          onOpenChange={setIsCreateDialogOpen}
        />
      )}

      {(pathname === '/settings/team' || pathname === '/settings/members') && (
        <InviteMemberDialog
          open={isCreateDialogOpen}
          onOpenChange={setIsCreateDialogOpen}
        />
      )}

      {pathname === '/deployments/voice' &&
        featureSet?.has(FeatureKey.VOICE) && (
          <VoiceProfileSheet
            open={isCreateDialogOpen}
            onOpenChange={setIsCreateDialogOpen}
            profile={null}
          />
        )}

      {pathname === '/deployments/troopers' && (
        <TrooperFormSheet
          open={isCreateDialogOpen}
          onOpenChange={setIsCreateDialogOpen}
        />
      )}
    </>
  )
}
