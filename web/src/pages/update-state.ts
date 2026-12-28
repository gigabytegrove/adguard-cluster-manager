export type UpdateComponent = {
  key: string
  name: string
  installed: string
  available: string
  update: boolean
  supported: boolean
  major: boolean
  notes?: string
  url?: string
  source?: string
}
export type UpdateNode = { node: string; name: string; ok: boolean; data?: UpdateComponent[] | null }
export const onDemand = (key: string) => key === 'os' || key === 'reboot'

export function summarizeUpdates(nodes: UpdateNode[]) {
  const choices = new Map<string, UpdateComponent>()
  const targets = new Map<string, { component: UpdateComponent; nodes: string[] }>()
  const external = new Map<string, { component: UpdateComponent; nodes: string[] }>()
  const pendingNodes = new Set<string>()
  let incomplete = nodes.length === 0
  for (const node of nodes) {
    if (!node.ok || !node.data?.length) { incomplete = true; continue }
    for (const c of node.data) {
      if (c.supported && !onDemand(c.key) && (!c.available || !c.installed)) incomplete = true
      if (c.update && !onDemand(c.key)) {
        const list = c.supported ? targets : external
        const id = JSON.stringify([c.key, c.available])
        const target = list.get(id) ?? { component: c, nodes: [] }
        if (!target.nodes.includes(node.name)) target.nodes.push(node.name)
        list.set(id, target)
        if (c.supported) pendingNodes.add(node.node)
      }
      if (c.supported && (c.update || onDemand(c.key))) {
        choices.set(c.key, { ...c, major: c.major || !!choices.get(c.key)?.major })
      }
    }
  }
  const options = [...choices.values()].map(c => {
    const versions = [...targets.values()].filter(t => t.component.key === c.key).map(t => t.component.available)
    return { ...c, available: versions.join(', ') }
  })
  return { options, targets: [...targets.values()], external: [...external.values()], affected: pendingNodes.size, incomplete }
}

export function selectedUpdates(options: UpdateComponent[], selection: string[] | null) {
  if (selection === null) return options.filter(c => !c.major && !onDemand(c.key)).map(c => c.key)
  return options.filter(c => selection.includes(c.key)).map(c => c.key)
}
