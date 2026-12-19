import { useContext, useMemo, type ReactNode } from 'react'
import { Link } from '@tanstack/react-router'
import { Check, FolderKanban } from 'lucide-react'
import { ui } from '@everstack/ui'
import { ThingMark } from '@/components/deployments-live/deployments-live'
import { projectFace } from '@/components/deployments-live/project-face'
import { useProjectCapabilities, useProjects } from '@/components/hosting/use-projects'
import { BarSwitcher, MENU_ITEM, NavigationAction } from '@/components/layout/shell/bar-menu'
import { usePublishScopeCrumbs, type ScopeCrumb } from '@/components/layout/shell/hosting-scope'
import { replayMask } from '@/lib/replay-privacy'
import { cn } from '@/lib/utils'
import type { DeploymentCard } from '@/server/hosting-deployments'
import type { ResolvedScope } from '@/server/hosting-scopes'
import { featureTitle, projectBase, type Feature } from './scope'

const { DropdownMenu, DropdownMenuTrigger, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel } = ui

/** A project's logo at any size: its face's, or a plain folder for an empty one. */
export function ProjectMark({ cards, size }: { cards: DeploymentCard[]; size: number }) {
  const face = projectFace(cards)
  if (face) return <ThingMark card={face} size={size} />
  if (size < 22) return <FolderKanban aria-hidden size={size} className="shrink-0 text-brand-main-400" />
  return <span className={cn('dp-pmark', size > 22 && 'dp-pmark-l')} aria-hidden><FolderKanban size={size > 22 ? 18 : 13} /></span>
}

type Choice = { id: string; name: string; to: string; mark?: ReactNode }

/** Project and environment names are customer text: shown masked, and in no attribute. */
function CrumbSwitcher({ what, name, mark, current, choices }: {
  what: 'project' | 'environment'
  name: string
  mark?: ReactNode
  current: string
  choices: Choice[]
}) {
  const run = useContext(NavigationAction)
  return (
    <DropdownMenu modal={false}>
      <DropdownMenuTrigger asChild>
        <BarSwitcher mark={mark} {...replayMask}><span className="sr-only">Switch {what}, </span>{name}</BarSwitcher>
      </DropdownMenuTrigger>
      <DropdownMenuContent className="w-64 p-1.5" align="start" sideOffset={6} collisionPadding={8}>
        <DropdownMenuLabel className="px-2 pb-1 pt-1.5 text-xs font-normal text-brand-main-400">{what === 'project' ? 'Projects' : 'Environments'}</DropdownMenuLabel>
        <div className="max-h-72 overflow-y-auto" {...replayMask}>
          {choices.map((choice) => (
            <DropdownMenuItem key={choice.id} asChild className={MENU_ITEM}>
              <Link to={choice.to as never} onClick={() => run()} aria-current={choice.id === current ? 'page' : undefined}>
                {choice.mark}
                <span className="min-w-0 flex-1 truncate">{choice.name}</span>
                {choice.id === current && <Check aria-hidden size={15} />}
              </Link>
            </DropdownMenuItem>
          ))}
        </div>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

const NO_CARDS: DeploymentCard[] = []

/** The environments of a project this caller can see things in. No read lists them yet. */
function environmentsOf(cards: DeploymentCard[], r: ResolvedScope) {
  const found = new Map<string, string>()
  for (const { thing } of cards) {
    if (thing.project?.id === r.project.id && thing.environment_id && thing.environment) found.set(thing.environment_id, thing.environment)
  }
  if (r.environment) found.set(r.environment.id, r.environment.name)
  return [...found].map(([id, name]) => ({ id, name })).sort((a, b) => a.name.localeCompare(b.name))
}

/**
 * Project, environment, thing (and a grown feature) in the top bar. The
 * project and the environment each become a switcher only where there is
 * another one to go to. Switching project or environment keeps the feature.
 */
export function useCrumbs(r: ResolvedScope, all: DeploymentCard[] = NO_CARDS, feature?: Feature) {
  const caps = useProjectCapabilities()
  const projects = useProjects(!!caps.data?.redesign && caps.data.enabled).data
  const crumbs = useMemo((): ScopeCrumb[] => {
    // The resolver's crumbs: project, then environment, then thing.
    const env = r.environment ? r.crumbs[1]?.path ?? r.path : r.path
    const tail = feature && !r.resource ? `/${feature}` : ''
    const inProject = (id: string) => all.filter((card) => card.thing.project?.id === id)
    const mark = <ProjectMark cards={inProject(r.project.id)} size={16} />
    const thing = r.resource && all.find((card) => card.thing.kind === r.resource!.kind && card.thing.id === r.resource!.id)
    const environments = environmentsOf(all, r)
    return [
      {
        // No project-wide page yet: the project crumb opens its environment too.
        label: r.project.name, to: env, mark,
        switcher: projects && projects.length > 1
          ? <CrumbSwitcher what="project" name={r.project.name} mark={mark} current={r.project.id} choices={projects.map((p) => ({
            id: p.id, name: p.name, to: projectBase(p.slug, 'production') + tail, mark: <ProjectMark cards={inProject(p.id)} size={16} />,
          }))} /> : undefined,
      },
      ...(r.environment ? [{
        label: r.environment.name, to: env,
        switcher: environments.length > 1
          ? <CrumbSwitcher what="environment" name={r.environment.name} current={r.environment.id}
            choices={environments.map((e) => ({ id: e.id, name: e.name, to: projectBase(r.project.slug, e.id) + tail }))} /> : undefined,
      }] : []),
      ...(r.resource ? [{ label: r.resource.name, to: r.path, mark: thing && <ThingMark card={thing} size={16} /> }] : []),
      ...(feature ? [{ label: featureTitle[feature], to: `${r.path}/${feature}` }] : []),
    ]
  }, [r, all, projects, feature])
  usePublishScopeCrumbs(crumbs)
}

/** A thing in no project is its own only crumb, with a grown feature after it. */
export function useUnplacedCrumbs(card: DeploymentCard | undefined, base: string, feature?: Feature) {
  const crumbs = useMemo((): ScopeCrumb[] | undefined => card && [
    { label: card.thing.name, to: base, mark: <ThingMark card={card} size={16} /> },
    ...(feature ? [{ label: featureTitle[feature], to: `${base}/${feature}` }] : []),
  ], [card, base, feature])
  usePublishScopeCrumbs(crumbs)
}
