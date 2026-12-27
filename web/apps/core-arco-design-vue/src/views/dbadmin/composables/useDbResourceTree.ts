import type { DbAdminInstance, DbDatabaseInfo, DbTableInfo } from '@/api/modules/dbadmin'
import apiDBA from '@/api/modules/dbadmin'

export const DB_ENGINE = {
  mysql: { label: 'MySQL', icon: 'i-logos:mysql-icon' },
  postgres: { label: 'PostgreSQL', icon: 'i-logos:postgresql' },
  redis: { label: 'Redis', icon: 'i-logos:redis' },
  mongo: { label: 'MongoDB', icon: 'i-logos:mongodb-icon' },
  neo4j: { label: 'Neo4j', icon: 'i-lucide:network' },
  s3: { label: 'S3', icon: 'i-logos:aws-s3' },
} satisfies Record<DbAdminInstance['type'], { label: string, icon: string }>

export interface ResourcePath {
  instanceId: number
  db: string
  schema: string
  table: string
}

export interface TreeSelection extends ResourcePath {
  type: DbAdminInstance['type'] | ''
  kind: string
  rows: number
}

export interface ResourceNode {
  key: string
  name: string
  selection: TreeSelection
  expandable: boolean
  database?: DbDatabaseInfo
  table?: DbTableInfo
}

interface Branch {
  instanceId: number
  children: ResourceNode[]
  request?: Promise<ResourceNode[] | undefined>
  failed?: boolean
}

export function resourceKey(path: ResourcePath) {
  return JSON.stringify([path.instanceId, path.db, path.schema, path.table])
}

export function sameResource(a: ResourcePath, b: ResourcePath) {
  return a.instanceId === b.instanceId && a.db === b.db && a.schema === b.schema && a.table === b.table
}

export function instanceSelection(instance?: DbAdminInstance): TreeSelection {
  return { instanceId: instance?.id ?? 0, type: instance?.type ?? '', db: '', schema: '', table: '', kind: '', rows: 0 }
}

export function isDatabaseLeaf(type: TreeSelection['type']) {
  return type === 'redis' || type === 's3' || type === 'neo4j'
}

function makeNode(selection: TreeSelection, name: string, expandable: boolean): ResourceNode {
  return { selection, name, key: resourceKey(selection), expandable }
}

async function fetchChildren(node: ResourceNode): Promise<ResourceNode[]> {
  const { instanceId, type, db, schema } = node.selection
  if (!db) {
    const databases = await apiDBA.databases(instanceId)
    return (databases ?? []).map(database => ({
      ...makeNode({ ...node.selection, db: database.name }, database.name, !isDatabaseLeaf(type)),
      database,
    }))
  }
  if (type === 'postgres' && !schema) {
    const schemas = await apiDBA.schemas(instanceId, db)
    if (schemas?.length) {
      return schemas.map(name => makeNode({ ...node.selection, schema: name }, name, true))
    }
  }
  const tables = await apiDBA.tables(instanceId, db, schema || undefined)
  return (tables ?? []).map(table => ({
    ...makeNode({ ...node.selection, table: table.name, kind: table.kind ?? '', rows: table.rows }, table.name, false),
    table,
  }))
}

export function useDbResourceTree(instances: () => DbAdminInstance[]) {
  const instanceMap = computed(() => new Map(instances().map(instance => [instance.id, instance])))
  const roots = computed(() => instances().map(instance => makeNode(instanceSelection(instance), instance.name, instance.running)))
  const branches = shallowReactive(new Map<string, Branch>())

  function load(node: ResourceNode, refresh = false) {
    const { key, selection } = node
    const previous = branches.get(key)
    if (!node.expandable || !instanceMap.value.get(selection.instanceId)?.running) {
      return Promise.resolve(undefined)
    }
    if (previous?.request) {
      return previous.request
    }
    if (!refresh && previous && !previous.failed) {
      return Promise.resolve(previous.children)
    }

    const branch: Branch = { instanceId: selection.instanceId, children: previous?.children ?? [] }
    branch.request = fetchChildren(node).then((children) => {
      if (branches.get(key) === branch) {
        branches.set(key, { instanceId: branch.instanceId, children })
        return children
      }
    }, () => {
      if (branches.get(key) === branch) {
        branches.set(key, { instanceId: branch.instanceId, children: branch.children, failed: true })
      }
      return undefined
    })
    branches.set(key, branch)
    return branch.request
  }

  async function locate(path: ResourcePath) {
    let node = roots.value.find(node => node.selection.instanceId === path.instanceId)
    for (const name of [path.db, path.schema, path.table].filter(Boolean)) {
      if (!node) {
        return
      }
      const children = await load(node)
      node = children?.find(node => node.name === name)
    }
    return node && sameResource(node.selection, path) ? node : undefined
  }

  watch(instanceMap, (current, previous) => {
    for (const [key, branch] of branches) {
      const instance = current.get(branch.instanceId)
      const old = previous.get(branch.instanceId)
      if (!instance?.running || !old || instance.type !== old.type || instance.host !== old.host || instance.port !== old.port) {
        branches.delete(key)
      }
    }
  })

  onBeforeUnmount(() => branches.clear())

  return { instanceMap, roots, branches, load, locate }
}
