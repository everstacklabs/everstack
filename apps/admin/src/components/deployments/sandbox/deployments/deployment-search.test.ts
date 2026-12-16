import { deploymentSelection } from './deployment-search'
import { expect, it, vi } from 'vitest'
import { Route as newDeployment } from '@/routes/deployments/sandboxes/$sandboxId/deployments/new'
import { Route as variables } from '@/routes/deployments/sandboxes/$sandboxId/deployments/variables'

vi.mock('./deployment-new', () => ({ DeploymentNew: () => null }))
vi.mock('./deployment-variables', () => ({ DeploymentVariables: () => null }))

const id = 'faf17982-fd5b-456f-9d4b-7a674127deee'

function validate(route: typeof newDeployment | typeof variables, query: string) {
  const schema = route.options.validateSearch
  if (!schema || !('parse' in schema)) throw new Error('Expected a search schema')
  const search = schema.parse(Object.fromEntries(new URLSearchParams(query)))
  return { ...search, ...deploymentSelection(search, true) }
}

it('parses the worker flag as a boolean and accepts only a database UUID for the connection', () => {
  const search = `?worker=true&database=${id.toUpperCase()}&start=example&build=example&password=example`
  expect(validate(newDeployment, search)).toEqual({ worker: true, database: id })
  expect(validate(variables, search)).toEqual({ database: id })
  expect(validate(newDeployment, '?worker=false')).toEqual({ worker: false })
})

it('ignores malformed selections and retains the existing release links', () => {
  const search = '?worker=yes&database=orders&from=release-id'
  expect(validate(newDeployment, search)).toEqual({ from: 'release-id' })
  expect(validate(variables, search)).toEqual({})
  expect(validate(newDeployment, '?rollback=older')).toEqual({ rollback: 'older' })
})

it('ignores worker and database selections on both routes when Hosting is off', () => {
  const search = { database: id, worker: 'true' }
  expect(deploymentSelection(search, false)).toEqual({})
  expect(deploymentSelection({ database: id }, false)).toEqual({})
})
