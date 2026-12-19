import type { DeploymentCard } from '@/server/hosting-deployments'

/**
 * The thing whose logo a project borrows, everywhere a project is drawn:
 * the first app or worker by id, else the first thing by id. Never by how a
 * thing is doing, so the logo holds still while apps fail, recover and ship.
 */
export function projectFace(cards: DeploymentCard[]): DeploymentCard | undefined {
  const byId = [...cards].sort((a, b) => (a.thing.id < b.thing.id ? -1 : a.thing.id > b.thing.id ? 1 : 0))
  return byId.find((card) => card.thing.kind === 'app' || card.thing.kind === 'worker') ?? byId[0]
}
