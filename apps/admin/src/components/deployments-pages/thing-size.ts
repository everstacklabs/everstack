import { sandboxSpec, sizeName, specWords } from '@/components/deployments/sandbox/sandbox-model'
import { useSandboxInstance, useSandboxMachines } from '@/hooks/deployments/use-sandbox'

/** A thing's machine size: the catalog's name for it, and "Medium, 2 vCPU, 4 GB" once read. */
export function useThingSize(id: string) {
  const instance = useSandboxInstance(id)
  const sizes = useSandboxMachines().data?.sizes ?? []
  const spec = instance.data ? sandboxSpec(instance.data) : undefined
  const name = spec ? sizeName(spec, sizes) : undefined
  const words = spec ? [name && name.charAt(0).toUpperCase() + name.slice(1), specWords(spec)].filter(Boolean).join(', ') : undefined
  return { id: name, words, sizes }
}
