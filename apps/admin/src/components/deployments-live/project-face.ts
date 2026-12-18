import type { DeploymentCard } from '@/server/hosting-deployments'
import { chip, liveRelease } from './copy'

const needsAttention = (card: DeploymentCard) => card.group === 'needs_you' || chip(card)?.tone === 'bad'

/**
 * The thing whose logo a project borrows, everywhere a project is drawn:
 * the app that needs attention, else an app with an address, else the first
 * app or worker by id, else the first thing. The overview says no address;
 * an app (never a worker) with a live release is served at one. Ties go by
 * id, so the logo moves only when one of these changes.
 */
export function projectFace(cards: DeploymentCard[]): DeploymentCard | undefined {
  const byId = [...cards].sort((a, b) => (a.thing.id < b.thing.id ? -1 : a.thing.id > b.thing.id ? 1 : 0))
  const apps = byId.filter((card) => card.thing.kind === 'app')
  return apps.find(needsAttention)
    ?? apps.find(liveRelease)
    ?? byId.find((card) => card.thing.kind === 'app' || card.thing.kind === 'worker')
    ?? byId[0]
}
