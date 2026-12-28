import { useState } from 'preact/hooks'
import { Any, api, can, policyID, selectPolicy, useApi } from '../lib'
import {
  Button, Check, confirmThen, Data, Dialog, Empty,
  Input, Link, Notice, Page, Problem, Section,
  Select, State, useAction,
} from '../ui'
import { AddNode } from './nodes'

type Policy = {
  id: string
  name: string
  revision: number
  nodes: string[]
  vips: string[]
}

type PolicyList = {
  ready: boolean
  policies: Policy[]
}

type Draft = {
  id?: string
  name: string
  source: string
  sections?: Record<string, unknown>
}

const assignedPolicy = (node: Any) => node.policyId || 'default'

const settings: [string, string][] = [
  ['Filtering', '/filtering'],
  ['DNS records', '/records'],
  ['Clients', '/clients'],
  ['Security', '/security'],
  ['Resolvers', '/resolvers'],
  ['Synchronization', '/sync'],
]

function NodeStatus({ node, policy }: { node: Any; policy: Policy }) {
  if (!node) return <State t="wait">Information unavailable</State>
  if (!node.online) return <State t="bad">Offline</State>

  const sync = node.live?.sync
  if (!sync) return <State t="wait">Waiting for status</State>

  if (sync.status === 'failed' || sync.status === 'error') {
    return <State t="bad">Synchronization failed</State>
  }

  if (
    sync.status !== 'synced' ||
    (sync.policyId || 'default') !== policy.id ||
    sync.revision !== policy.revision
  ) {
    return <State t="wait">Applying policy</State>
  }

  if (!node.live?.agh?.dnsOk) {
    return <State t="bad">DNS check failing</State>
  }

  if (node.maintenance) {
    return <State t="warn">Synced · maintenance</State>
  }

  return <State t="ok">Synced · DNS healthy</State>
}

export function Policies() {
  const q = useApi<PolicyList>(
    '/policies',
    ['cluster', 'config', 'sync'],
    15000,
  )
  const nodes = useApi<Any[]>(
    '/nodes',
    ['cluster', 'status', 'sync', 'vip'],
    10000,
  )
  const vips = useApi<Any>(
    '/vips',
    ['cluster', 'vip', 'status'],
    10000,
  )
  const cluster = useApi<Any>(
    '/cluster',
    ['cluster', 'status', 'config'],
    15000,
  )

  const [edit, setEdit] = useState<Draft | null>(null)
  const [enroll, setEnroll] = useState<Policy | null>(null)
  const [assign, setAssign] = useState<Policy | null>(null)

  const act = useAction()
  const admin = can('admin')

  const writable = cluster.data?.cluster?.writable === true &&
    !cluster.error

  const ready = !!q.data?.ready && !q.error && writable
  const inventoryReady = !!nodes.data && !!vips.data &&
    !nodes.error && !vips.error

  const refresh = async () => {
    await Promise.all([
      q.reload(),
      nodes.reload(),
      vips.reload(),
      cluster.reload(),
    ])
  }

  const create = (source = policyID(), name = '') => {
    const valid = q.data?.policies.some(p => p.id === source)
    setEdit({
      name,
      source: valid ? source : 'default',
    })
  }

  const download = async (id: string) => {
    const data = await api('GET', '/policies/' + id + '/export')
    const url = URL.createObjectURL(new Blob(
      [JSON.stringify(data, null, 2)],
      { type: 'application/json' },
    ))
    const a = document.createElement('a')
    a.href = url
    a.download = 'agcm-' + id + '.json'
    a.click()
    setTimeout(() => URL.revokeObjectURL(url), 1000)
  }

  return <Page
    title="DNS policies"
    about="Manage independent DNS configurations and choose which servers use each one."
    actions={admin && <Button
      kind="primary"
      disabled={!ready}
      onClick={() => create()}
    >Create policy</Button>}
  >
    <Problem text={act.error}/>

    <div class="mb-6 border-b border-line pb-5">
      <h2 class="mb-3">Set up a DNS policy</h2>
      <ol class="grid sm:grid-cols-3 gap-4 list-decimal pl-5">
        <li>
          <b>Create</b>
          <p class="hint">Copy an existing policy or import a saved configuration.</p>
        </li>
        <li>
          <b>Configure</b>
          <p class="hint">Choose filters, DNS records, clients and upstream resolvers.</p>
        </li>
        <li>
          <b>Assign</b>
          <p class="hint">Connect DNS nodes, verify synchronization and configure service addresses.</p>
        </li>
      </ol>
    </div>

    <Data q={q} skeleton="table">{d => <>
      {!d.ready && <Notice
        t="warn"
        title="Additional policies require compatible cluster members"
      >
        Existing DNS service continues to work. All enrolled nodes
        must support DNS policies before creating or reassigning one.
        Open <Link to="/updates">Updates</Link> to review installed versions.
      </Notice>}

      {!writable && <Notice
        t="warn"
        title="Policy changes are temporarily unavailable"
      >
        {!cluster.data
          ? 'Checking cluster availability.'
          : 'The cluster cannot currently accept configuration changes.'}
        {' '}<Link to="/cluster">View cluster status</Link>
      </Notice>}

      {!admin && <Notice t="off" title="Policy membership is administrator-managed">
        You can inspect policies and their assigned nodes. An administrator
        is required to create, rename, delete or reassign a policy.
      </Notice>}

      {nodes.error && <Notice t="warn" title="Node information could not be refreshed">
        {nodes.error}
      </Notice>}

      {vips.error && <Notice t="warn" title="Virtual address information could not be refreshed">
        {vips.error}
      </Notice>}

      {d.policies.map(p => <Section
        key={p.id}
        title={p.name}
        about={
          `Revision ${p.revision} · ${p.nodes.length} DNS nodes · ` +
          `${p.vips.length} virtual addresses`
        }
        actions={<>
          <Button small onClick={() => selectPolicy(p.id, '/filtering')}>
            {can('operator') ? 'Edit DNS settings' : 'View DNS settings'}
          </Button>
          {admin && <>
            <Button small disabled={!ready}
              onClick={() => create(p.id, p.name + ' copy')}>
              Duplicate
            </Button>
            <Button small busy={act.busy}
              onClick={() => void act.run(() => download(p.id))}>
              Export
            </Button>
            <Button small disabled={!ready}
              onClick={() => setEdit({
                id: p.id, name: p.name, source: p.id,
              })}>
              Rename
            </Button>
            {p.id !== 'default' && <Button
              small
              kind="danger"
              disabled={!ready || !!p.nodes.length || !!p.vips.length}
              onClick={() => confirmThen({
                title: 'Delete ' + p.name + '?',
                body: 'Its configuration and revision history will be removed. Export it first if you need a copy.',
                action: 'Delete policy',
                danger: true,
                run: async () => {
                  await api('DELETE', '/policies/' + p.id)
                  if (policyID() === p.id) {
                    selectPolicy('default', '/policies')
                  } else {
                    await refresh()
                  }
                },
              })}
            >Delete</Button>}
          </>}
        </>}
      >
        <div class="mb-5">
          <h3 class="mb-2">DNS configuration</h3>
          <div class="flex flex-wrap gap-x-4 gap-y-2">
            {settings.map(([label, path]) =>
              <Button key={path} small kind="quiet"
                onClick={() => selectPolicy(p.id, path)}>
                {label}
              </Button>
            )}
          </div>
        </div>

        <div class="grid lg:grid-cols-2 gap-6">
          <div class="min-w-0">
            <h3 class="mb-3">Assigned DNS nodes</h3>

            {p.nodes.length ? p.nodes.map(id => {
              const n = nodes.data?.find(x => x.id === id)
              return <div key={id}
                class="py-2 border-b border-line flex flex-wrap justify-between gap-2">
                <div class="min-w-0">
                  <Link to={'/nodes/' + id} class="font-semibold">
                    {n?.name ?? id}
                  </Link>
                  {n?.clusterAddr && <div class="hint mono break-all">
                    {n.clusterAddr.replace(/:\d+$/, '')}
                  </div>}
                </div>
                <NodeStatus node={n} policy={p}/>
              </div>
            }) : <Empty>
              No DNS nodes are assigned to this policy.
              It will not serve DNS until a node joins or is assigned.
            </Empty>}

            {admin && <div class="flex flex-wrap gap-2 mt-3">
              <Button
                kind="primary"
                small
                disabled={!writable || !q.data || !!q.error ||
                  (!d.ready && p.id !== 'default')}
                onClick={() => setEnroll(p)}
              >Add new node</Button>
              <Button
                small
                disabled={!ready || !inventoryReady}
                onClick={() => setAssign(p)}
              >Assign existing node</Button>
            </div>}

            {p.nodes.length === 1 && <p class="hint mt-3">
              Add another DNS node if you want redundancy for this policy.
            </p>}
          </div>

          <div class="min-w-0">
            <h3 class="mb-3">Virtual DNS addresses</h3>
            {p.vips.length ? p.vips.map(id => {
              const v = vips.data?.vips?.find(
                (x: Any) => x.vip.id === id,
              )
              return <div key={id}
                class="py-2 border-b border-line flex flex-wrap justify-between gap-2">
                <span class="mono break-all">{v?.vip.address ?? id}</span>
                <State t={
                  !v ? 'wait' :
                  !v.vip.enabled ? 'off' :
                  v.duplicate || v.owners?.length > 1 ? 'bad' :
                  v.owners?.length === 1 ? 'ok' : 'warn'
                }>{
                  !v ? 'Checking' :
                  !v.vip.enabled ? 'Disabled' :
                  v.duplicate || v.owners?.length > 1 ? 'Ownership conflict' :
                  v.owners?.length === 1 ? 'In service' : 'No owner'
                }</State>
              </div>
            }) : <Empty>
              No floating DNS addresses are configured.
              Nodes can still answer on their fixed addresses.
            </Empty>}
            <div class="mt-3">
              <Button small onClick={() => selectPolicy(p.id, '/vips')}>
                Manage virtual IPs
              </Button>
            </div>
            <p class="hint mt-3">
              A virtual address can only be served by nodes assigned
              to its own policy.
            </p>
          </div>
        </div>

        {p.id !== 'default' && (!!p.nodes.length || !!p.vips.length) &&
          <p class="hint mt-4">
            Remove the policy's virtual addresses and reassign its nodes
            before deleting it.
          </p>}
      </Section>)}

      {edit && <EditPolicy
        edit={edit}
        policies={d.policies}
        ready={ready}
        close={() => setEdit(null)}
        saved={async () => {
          setEdit(null)
          await refresh()
        }}
      />}

      {enroll && <AddNode
        initialPolicy={enroll.id}
        onClose={() => {
          setEnroll(null)
          void refresh()
        }}
      />}

      {assign && <AssignNode
        policy={d.policies.find(p => p.id === assign.id) ?? assign}
        policies={d.policies}
        nodes={nodes.data ?? []}
        vips={vips.data?.vips ?? []}
        ready={ready && inventoryReady &&
          d.policies.some(p => p.id === assign.id)}
        refresh={refresh}
        close={() => setAssign(null)}
      />}
    </>}</Data>

    <p class="hint">
      Each node runs one DNS policy at a time. To retain the
      configuration of an independent AdGuard Home installation,
      select “Adopt as a new policy” when enrolling it.
    </p>
  </Page>
}

function EditPolicy({
  edit, policies, ready, close, saved,
}: {
  edit: Draft
  policies: Policy[]
  ready: boolean
  close: () => void
  saved: () => Promise<void>
}) {
  const [f, set] = useState(edit)
  const act = useAction()
  const nameBytes = new TextEncoder().encode(f.name.trim()).length
  const valid = ready && nameBytes > 0 && nameBytes <= 64 &&
    (f.id || policies.some(p => p.id === f.source))

  return <Dialog
    title={f.id ? 'Rename policy' : 'Create DNS policy'}
    onClose={() => !act.busy && close()}
    footer={<>
      <Button disabled={act.busy} onClick={close}>Cancel</Button>
      <Button
        kind="primary"
        busy={act.busy}
        disabled={!valid}
        onClick={() => void act.run(async () => {
          await api(
            f.id ? 'PATCH' : 'POST',
            f.id ? '/policies/' + f.id : '/policies',
            f.id
              ? { name: f.name.trim() }
              : {
                name: f.name.trim(),
                source: f.source,
                sections: f.sections,
              },
          )
          await saved()
        }, 'Policy saved')}
      >Save</Button>
    </>}
  >
    <Problem text={act.error}/>
    <Input
      label="Policy name"
      value={f.name}
      hint="Use a descriptive name, such as Home, Guests or Office."
      disabled={act.busy}
      onChange={name => set({ ...f, name })}
      autofocus
    />

    {nameBytes > 64 && <p class="text-err">
      The policy name must not exceed 64 UTF-8 bytes.
    </p>}

    {!f.id && <>
      <Select
        label="Start with a copy of"
        value={f.source}
        disabled={act.busy}
        options={policies.map(p => [p.id, p.name])}
        onChange={source => set({ ...f, source })}
      />

      <div>
        <label class="btn">
          Import exported policy
          <input
            class="sr-only"
            type="file"
            accept=".json,application/json"
            disabled={act.busy}
            onChange={e => {
              const file = e.currentTarget.files?.[0]
              if (!file) return
              void act.run(async () => {
                if (file.size > 20 * 1024 * 1024) {
                  throw Error('The policy file exceeds 20 MiB.')
                }
                const data = JSON.parse(await file.text())
                if (!data || !data.sections ||
                    typeof data.sections !== 'object' ||
                    Array.isArray(data.sections) ||
                    !Object.keys(data.sections).length) {
                  throw Error('The file does not contain an AGCM policy.')
                }
                set(old => ({
                  ...old,
                  name: typeof data.name === 'string' ? data.name : old.name,
                  sections: data.sections,
                }))
              })
            }}
          />
        </label>
      </div>

      {f.sections && <>
        <Notice t="ok" title="Policy imported">
          Imported sections override the selected source policy.
          Sections not present in the import retain the source values.
        </Notice>
        <div>
          <Button small onClick={() => set({
            ...f, sections: undefined,
          })}>Remove imported configuration</Button>
        </div>
      </>}

      <p class="hint">
        Creating a policy does not change DNS service on any
        existing node. Configure the new policy before assigning nodes.
      </p>
    </>}
  </Dialog>
}

function AssignNode({
  policy, policies, nodes, vips, ready, close, refresh,
}: {
  policy: Policy
  policies: Policy[]
  nodes: Any[]
  vips: Any[]
  ready: boolean
  close: () => void
  refresh: () => Promise<void>
}) {
  const [id, setId] = useState('')
  const [confirmed, setConfirmed] = useState('')
  const act = useAction()

  const candidates = nodes.filter(n => assignedPolicy(n) !== policy.id)
  const node = candidates.find(n => n.id === id)
  const source = policies.find(p => p.id === assignedPolicy(node ?? {}))
  const memberships = node ? vips.filter(v =>
    v.vip?.members?.some((m: Any) => m.node === node.id),
  ) : []
  const owned = node?.live?.vip?.owned ?? []
  const running = node?.live?.vip?.running === true
  const vipError = node?.live?.vip?.error
  const confirmationKey = node
    ? `${node.id}:${assignedPolicy(node)}:${policy.id}:${policy.revision}`
    : ''

  const eligible = !!node && ready && node.online &&
    node.maintenance && memberships.length === 0 &&
    owned.length === 0 && !running && !vipError

  return <Dialog
    title={'Assign a node to ' + policy.name}
    wide
    onClose={() => !act.busy && close()}
    footer={<>
      <Button disabled={act.busy} onClick={close}>Cancel</Button>
      <Button
        kind="primary"
        disabled={!eligible || confirmed !== confirmationKey}
        busy={act.busy}
        onClick={() => void act.run(async () => {
          if (!eligible || !node || confirmed !== confirmationKey) return
          await api('POST', '/nodes/' + node.id + '/policy', {
            policyId: policy.id,
            confirm: true,
          })
          await refresh()
          close()
        }, 'Assignment saved. Verify synchronization before returning the node to service.')}
      >Apply policy</Button>
    </>}
  >
    <Problem text={act.error}/>

    {!candidates.length ? <Empty>
      All existing nodes already use this policy.
      Add a new node if you need another DNS server.
    </Empty> : <Select
      label="Select existing node"
      value={id}
      disabled={act.busy}
      options={[
        ['', 'Choose a node'],
        ...candidates.map(n => [
          n.id,
          `${n.name} — ${policies.find(
            p => p.id === assignedPolicy(n),
          )?.name ?? assignedPolicy(n)}`,
        ] as [string, string]),
      ]}
      onChange={value => {
        setId(value)
        setConfirmed('')
      }}
    />}

    {node && <>
      <div class="grid sm:grid-cols-2 gap-4 border-b border-line pb-4">
        <div>
          <p class="hint">Current policy</p>
          <p class="font-semibold">
            {source?.name ?? assignedPolicy(node)}
          </p>
        </div>
        <div>
          <p class="hint">Destination policy</p>
          <p class="font-semibold">{policy.name}</p>
          <p class="hint">Revision {policy.revision}</p>
        </div>
      </div>

      <h3>Assignment requirements</h3>

      <ul class="grid gap-3">
        <li>
          <State t={node.online ? 'ok' : 'bad'}>
            {node.online ? 'Node is reachable' : 'Node must be online'}
          </State>
        </li>
        <li>
          <State t={node.maintenance ? 'ok' : 'warn'}>
            {node.maintenance
              ? 'Maintenance mode is enabled'
              : 'Maintenance mode is required'}
          </State>
        </li>
        <li>
          <State t={!memberships.length ? 'ok' : 'warn'}>
            {!memberships.length
              ? 'No existing VIP memberships'
              : 'Remove this node from its existing VIP memberships'}
          </State>
          {!!memberships.length &&
            <ul class="pl-5 list-disc mt-1">
              {memberships.map(v =>
                <li key={v.vip.id}>{v.vip.address}</li>
              )}
            </ul>}
        </li>
        <li>
          <State t={!owned.length && !running && !vipError ? 'ok' : 'warn'}>
            {!owned.length && !running && !vipError
              ? 'No reported active virtual addresses'
              : 'Wait for virtual addresses to be released'}
          </State>
        </li>
      </ul>

      {!eligible && <Notice t="warn" title="Complete the requirements before applying">
        <p>
          Ensure another DNS server can serve affected clients first.
          Do not remove an address still required by DHCP clients.
        </p>
        <div class="flex flex-wrap gap-2 mt-3">
          <Link class="btn btn-sm" to={'/nodes/' + node.id}>
            Open node
          </Link>
          <Link class="btn btn-sm" to="/vips">
            Manage existing VIPs
          </Link>
          <Button small busy={act.busy}
            onClick={() => void act.run(refresh)}>
            Refresh status
          </Button>
        </div>
      </Notice>}

      <Notice t="warn" title="Review the effect on DNS clients">
        Applying {policy.name} replaces this node's managed DNS
        configuration, clears its previous policy-specific overrides
        and changes the filtering received by clients using its fixed
        address. Keep the node in maintenance until its new policy
        synchronizes and DNS has been verified.
      </Notice>

      <Check
        label="I understand that this replaces the node's managed DNS configuration."
        checked={confirmed === confirmationKey}
        disabled={!eligible || act.busy}
        onChange={checked => setConfirmed(
          checked ? confirmationKey : '',
        )}
      />
    </>}

    {!ready && <Notice t="warn" title="Assignment is unavailable">
      Current cluster, policy, node and VIP information is required
      before changing membership.
    </Notice>}
  </Dialog>
}
