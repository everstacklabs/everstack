import { useEffect, useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { Star } from 'lucide-react'
import { toast } from '@everstack/ui/components'
import { useHostingIdentity } from '@/hooks/use-hosting-capabilities'
import { useDeploymentsPersonal } from '@/lib/hosting-redesign'
import { replayBlock } from '@/lib/replay-privacy'
import {
  notifyPlaces, PINS_MAX, setProjectPin, setServerPin, setServerProjectPin, setThingPin, useProjectStars, useThingPinned,
  type Place, type StarredProject,
} from './places'

/** The star that keeps a project or a thing in Pinned, the same wherever it is drawn. */
export function StarButton({ name, pressed, onToggle, className }: {
  name: string; pressed: boolean; onToggle: () => void; className: string
}) {
  return (
    <button type="button" {...replayBlock} aria-label={'Favourite ' + name} className={className} aria-pressed={pressed}
      onClick={onToggle}><Star size={15} aria-hidden /></button>
  )
}

const FULL = `Pinned is full (${PINS_MAX})`
const FAILED = 'Couldn’t save the star. Try again.'

function tell(saved: ReturnType<typeof setServerPin>) {
  saved.then((answer) => {
    if (answer === 'full') toast.error(FULL)
    else if (answer !== 'ok') toast.error(FAILED)
  }, () => toast.error(FAILED))
}

function readStars(storage: string) {
  try {
    const ids: unknown = JSON.parse(localStorage.getItem(storage) || '[]')
    if (Array.isArray(ids)) return new Set<string>(ids.filter((id) => typeof id === 'string'))
  } catch { /* Browsers can disable site storage. */ }
  return new Set<string>()
}

/**
 * The starred projects of one person. Its caller remounts on a gateway,
 * organization or user change.
 */
export function useFavourites(key: readonly unknown[]) {
  const storage = 'hosting-favourites:' + JSON.stringify(key)
  const [favourite, set] = useState(() => readStars(storage))
  // With server Pinned, a star is a server pin of the project.
  const identity = useHostingIdentity()
  const client = useQueryClient()
  const stars = useProjectStars()
  // Switched off while this page is open: stars changed meanwhile are in
  // this browser's copy, not in the state from when the page opened.
  const onServer = !!stars
  const was = useRef(onServer)
  useEffect(() => {
    if (was.current && !onServer) set(readStars(storage))
    was.current = onServer
  }, [onServer, storage])
  if (stars && identity?.[2]) {
    return {
      favourite: stars,
      toggle(project: StarredProject) { tell(setServerProjectPin(client, identity, project, !stars.has(project.id))) },
    }
  }
  function toggle(project: StarredProject) {
    const next = new Set(favourite)
    const pinned = !next.delete(project.id)
    if (pinned) next.add(project.id)
    set(next)
    try { localStorage.setItem(storage, JSON.stringify([...next])) } catch { /* Keep the session selection. */ }
    // A starred project is Pinned in the sidebar, under its name.
    if (key[2]) setProjectPin(key, project, pinned)
    notifyPlaces()
  }
  return { favourite, toggle }
}

/** The star in a project page's header. */
export function ProjectStar({ project }: { project: StarredProject }) {
  const identity = useHostingIdentity()
  if (!identity?.[2]) return null
  return <OneProjectStar key={JSON.stringify(identity)} identity={identity} project={project} />
}

function OneProjectStar({ identity, project }: { identity: readonly unknown[]; project: StarredProject }) {
  const { favourite, toggle } = useFavourites(identity)
  return <StarButton name={project.name} pressed={favourite.has(project.id)} onToggle={() => toggle(project)} className="hosting-control dp-star" />
}

/** The star in a thing page's header. */
export function ThingStar({ place }: { place: Place }) {
  const identity = useHostingIdentity()
  const personal = useDeploymentsPersonal()
  const client = useQueryClient()
  const pinned = useThingPinned(place)
  if (!identity?.[2]) return null
  function toggle() {
    if (personal) tell(setServerPin(client, identity!, place, !pinned))
    else if (setThingPin(identity!, place, !pinned) === 'full') toast.error(FULL)
  }
  return <StarButton name={place.name} pressed={pinned} onToggle={toggle} className="hosting-control dp-star" />
}
