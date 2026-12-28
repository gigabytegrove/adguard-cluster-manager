import type { ComponentChildren } from 'preact'
import { useEffect, useState } from 'preact/hooks'
import { Any, api, bytes } from '../lib'
import { Button, Check, Diff, Facts, Icon, Input, Notice, NumberInput, Problem, Select, State, useAction } from '../ui'

const blank = { mode: '', agh: '', nodeName: '', address: '', clusterName: 'Home DNS', adminUser: 'admin', adminPassword: '', again: '', token: '', joinAddress: '', acceptReplace: false, aghDir: '', aghUrl: '', aghUser: '', aghPassword: '', aghWebHost: '0.0.0.0', aghWebPort: 3000, dnsHost: '0.0.0.0', dnsPort: 53, resolver: true, useResolver: true, failover: true, fixStub: true, startBlocklist: true }
type Step = 'code' | 'mode' | 'node' | 'dns' | 'join' | 'review' | 'run'

export function Setup({ onDone }: { onDone: () => void }) {
  const [step, setStep] = useState<Step>('code')
  const [code, setCode] = useState('')
  const [m, setM] = useState<Any>(null)
  const [found, setFound] = useState<Any[]>([])
  const [migration, setMigration] = useState<Any>(null)
  const [f, setF] = useState<Any>(blank)
  const [prev, setPrev] = useState<Any>(null)
  const [adg, setAdg] = useState<Any>(null)
  const [prog, setProg] = useState<Any>(null)
  const act = useAction()
  const S = (p: Any) => {
    const previewFields = ['mode', 'token', 'joinAddress', 'agh', 'aghUrl', 'aghDir', 'aghUser', 'aghPassword']
    const invalidatesPreview = previewFields.some(k => Object.prototype.hasOwnProperty.call(p, k) && p[k] !== f[k])
    if (invalidatesPreview) setPrev(null)
    setF((o: Any) => ({
      ...o,
      ...p,
      ...(invalidatesPreview ? { acceptReplace: false } : {}),
    }))
  }
  const H = { 'X-Setup-Code': code.trim() }
  const chooseMode = (mode: 'create' | 'join', joinAddress = '') => {
    setPrev(null)
    S({ mode, joinAddress, token: '', acceptReplace: false })
  }
  const inspect = async () => { const d = await api<Any>('GET', '/setup/inspect', undefined, H); setM(d.machine); setFound(d.discovered); setMigration(d.migrationTarget); return {...d.machine,migrationTarget:d.migrationTarget} }
  useEffect(() => { document.title = 'Set up – AdGuard Cluster Manager'; void api<Any>('GET', '/setup/status').then(s => { if (s.busy || s.done || s.recoveryRequired) { setProg(s); setStep('run') } }).catch(() => {}) }, [])
  useEffect(() => {
    if (step !== 'run') return
    const t = setInterval(async () => { try { setProg(await api('GET', '/setup/status')) } catch { /* the certificate changes when the node joins; polling continues */ } }, 1000)
    return () => clearInterval(t)
  }, [step])
  useEffect(() => { if (step !== 'mode') return; const t = setInterval(() => void inspect().catch(() => {}), 8000); return () => clearInterval(t) }, [step])
  const begin = () => act.run(async () => { const x = await inspect(); S({ ...(x.migrationTarget ? {mode:'join'} : {}), nodeName: x.hostname, address: x.primary, agh: x.agh.present ? 'adopt' : 'fresh', aghUrl: x.agh.url || '', aghUser: x.agh.users?.[0] ?? '', useResolver: !x.agh.present, failover: x.vipPossible }); setStep('mode') })
  const request = () => { const { again, ...r } = f; void again; return { ...r, confirmCreate: false, joinReview: prev?.review ?? '' } }
  const clusters = [...new Map(found.filter(d => d.cluster).map(d => [d.cluster, d])).values()]
  const order: Step[] = f.mode === 'join' ? ['mode', 'node', 'dns', 'join', 'review'] : ['mode', 'node', 'dns', 'review'], at = order.indexOf(step)
  const next = () => setStep(order[at + 1])
  const Nav = ({ ok = true, label = 'Continue', onNext = next as () => unknown }: { ok?: boolean; label?: string; onNext?: () => unknown }) => <div class="flex gap-2 mt-6"><Button onClick={() => { act.run(async () => {}); setStep(order[at - 1] ?? 'mode') }} disabled={at <= 0}>Back</Button><Button kind="primary" busy={act.busy} disabled={!ok} onClick={() => void onNext()}>{label}</Button></div>
  const box = (title: string, about: ComponentChildren, body: ComponentChildren) => <main class="min-h-dvh px-4 py-8 sm:py-14 grid justify-center content-start"><div class="w-[min(44rem,calc(100vw-2rem))]">
    <div class="flex items-center gap-3 mb-6"><img src="/icon.svg" alt="" width="32" height="32" /><span class="font-semibold">AdGuard Cluster Manager</span>{at >= 0 && <span class="text-dim ml-auto">Step {at + 1} of {order.length}</span>}</div>
    <h1>{title}</h1>{about && <p class="text-dim mt-1.5 mb-5">{about}</p>}<Problem text={act.error} />{body}</div></main>
  const choice = (sel: boolean, on: () => void, t: string, h: ComponentChildren) => <button type="button" aria-pressed={sel} onClick={on} class={'panel text-left p-4 flex gap-3 items-start ' + (sel ? '!border-accent outline outline-1 outline-accent' : 'hover:bg-sunken')}><span class={'mt-1 size-4 rounded-full border-2 grid place-items-center shrink-0 ' + (sel ? 'border-accent' : 'border-line2')}>{sel && <span class="size-2 rounded-full bg-accent" />}</span><span><b class="font-semibold">{t}</b><span class="hint block">{h}</span></span></button>

  if (step === 'code') return box('Set up this node', <>Only someone with access to this machine can set it up. On it, run <span class="mono">sudo agcm setup-code</span> and enter the code.</>, <form class="grid gap-4 max-w-xs" onSubmit={e => { e.preventDefault(); void begin() }}><Input label="Setup code" mono value={code} onChange={setCode} placeholder="XXXX-XXXX-XXXX" autofocus required /><div><Button type="submit" kind="primary" busy={act.busy}>Continue</Button></div></form>)
  if (step === 'run') {
    const recovery = prog?.recoveryRequired && !prog?.busy; const done = prog?.done && prog?.verifiedMember && !recovery, err = prog?.error
    return box(done ? 'This node is ready' : recovery ? 'Enrollment needs recovery' : err ? 'Setup stopped' : 'Installing', done ? '' : recovery ? 'Cluster identity may already have been committed. Do not create another cluster or remove certificates. Check the destination cluster and run agcm setup-state on this node.' : err ? 'Setup stopped before completion. Review the reason and recorded steps.' : 'This takes a few minutes. You can close this page; the work continues.', <>
      {err && <Notice t="bad" title="Reason">{err}</Notice>}
      <ol class="panel divide-y divide-line">{prog?.steps?.map((s: Any, i: number) => <li key={i} class="px-4 py-2.5"><State t={({ done: 'ok', running: 'wait', failed: 'bad', undone: 'off' } as Any)[s.status]}><span class="text-ink">{s.name}</span></State>{s.detail && <p class="hint pl-[1.4rem] [overflow-wrap:anywhere]">{s.detail}</p>}</li>)}</ol>
      <div class="mt-5">{done && <><p class="mb-3">Sign in with {f.mode === 'join' ? 'your cluster account' : 'the administrator you just created'}. Then configure your DHCP server to advertise only the DNS addresses assigned to this network's policy.</p><Button kind="primary" onClick={onDone}>Open the interface</Button></>}{err && !recovery && !prog?.busy && <Button onClick={() => { setProg(null); setPrev(null); setStep(m ? (f.mode === 'join' ? 'join' : 'review') : 'code') }}>Back to the settings</Button>}{recovery && prog?.verifiedMember && <Button onClick={onDone}>Open management interface</Button>}</div></>)
  }
  if (step === 'mode') return box('What do you want to do?', '', <>
    {m.blockers.map((b: string) => <Notice key={b} t="bad" title={b} />)}{m.warnings.map((b: string) => <Notice key={b} t="warn" title={b} />)}
    {migration && <Notice t="warn" title="Migration destination">{migration.clusterName} — {migration.policyName}. Use the reviewed destination token. Independent creation is disabled.</Notice>}
    <div class="grid gap-3">{!migration && choice(f.mode === 'create', () => chooseMode('create'), 'Create an independent cluster', 'Use separate administration, DNS configuration and virtual addresses. Discovered clusters will not be joined.')}{choice(f.mode === 'join', () => chooseMode('join'), 'Join an existing cluster', <>Share cluster management while using an existing or separate DNS policy. Generate a policy-specific enrollment token under Nodes → Add node on the destination cluster.</>)}</div>
    <h2 class="mt-7 mb-2">Clusters found on this network</h2>{clusters.length ? <ul class="panel divide-y divide-line">{clusters.map(c => <li key={c.cluster} class="px-4 py-2.5 flex flex-wrap justify-between gap-2"><span><b class="font-semibold">{c.clusterName}</b> <span class="hint mono">{c.address}</span></span><Button small onClick={() => chooseMode('join', c.clusterAddr)}>Select cluster</Button></li>)}</ul> : <p class="hint">None so far. The search continues while this page is open. You can join a cluster on another network with its token.</p>}
    <h2 class="mt-7 mb-2">This machine</h2><Facts items={[['System', m.distro], ['Architecture', m.arch], ['Memory', bytes(m.memory)], ['Free disk space', bytes(m.diskFree)], ['AdGuard Home', m.agh.present ? `found${m.agh.version ? ' ' + m.agh.version : ''}${m.agh.container ? ', in a container' : ''}` : 'not installed'], ['Port 53', m.port53 ? 'used by ' + m.port53 : 'free'], ['Unbound', m.resolver ? 'found ' + m.resolver : 'will be installed'], ['Virtual addresses', m.vipPossible ? 'possible' : 'not on this system']]} />
    <Nav ok={!!f.mode && !m.blockers.length} /></>)
  if (step === 'node') { const pw = f.mode === 'create' && f.adminPassword.length > 0 && f.adminPassword.length < 10; return box('Name and access', '', <div class="grid gap-4">
    <Input label="Name of this node" value={f.nodeName} onChange={nodeName => S({ nodeName })} /><Select label="Address other nodes use to reach this one" hint="It must stay the same. Reserve it in your router if the machine uses DHCP." value={f.address} onChange={address => S({ address })} options={m.addresses.map((a: Any) => [a.address, `${a.address} (${a.interface})`])} />
    {f.mode === 'create' && <><Input label="Cluster name" value={f.clusterName} onChange={clusterName => S({ clusterName })} /><h2 class="mt-2">Administrator</h2><Input label="User name" value={f.adminUser} onChange={adminUser => S({ adminUser })} autocomplete="username" /><Input label="Password" type="password" hint={pw ? 'Use at least 10 characters.' : 'At least 10 characters. It works on every node of this cluster.'} value={f.adminPassword} onChange={adminPassword => S({ adminPassword })} autocomplete="new-password" /><Input label="Repeat password" type="password" value={f.again} onChange={again => S({ again })} autocomplete="new-password" />{f.again && f.again !== f.adminPassword && <p class="text-err">The passwords are different.</p>}</>}
    <Nav ok={!!f.nodeName && !!f.address && (f.mode === 'join' || f.adminPassword.length >= 10 && f.again === f.adminPassword && !!f.clusterName && !!f.adminUser)} /></div>) }
  if (step === 'dns') { const adopt = f.agh === 'adopt'; return box('DNS on this node', '', <div class="grid gap-4">
    <div class="grid gap-3">{choice(!adopt, () => { setAdg(null); S({ agh: 'fresh', useResolver: true }) }, 'Install AdGuard Home', m.agh.present && !m.agh.container ? 'Not available: it is already installed here.' : 'The current official release, downloaded from AdGuard and checked against its checksum.')}{choice(adopt, () => S({ agh: 'adopt', useResolver: false }), 'Keep the AdGuard Home that is already here', 'Its settings, lists, clients, certificates and password stay. A copy of its configuration is saved first.')}</div>
    {!adopt && m.agh.present && !m.agh.container && <Notice t="warn" title="Choose “Keep” to continue">Setup never replaces an existing installation.</Notice>}
    {adopt && <div class="panel p-4 grid sm:grid-cols-2 gap-4"><Input label="Web address of AdGuard Home" mono value={f.aghUrl} onChange={aghUrl => { setAdg(null); S({ aghUrl }) }} placeholder="http://127.0.0.1:3000" /><Input label="Folder, if it is not in the usual place" mono value={f.aghDir} onChange={aghDir => { setAdg(null); S({ aghDir }) }} placeholder="/opt/AdGuardHome" /><Input label="User" value={f.aghUser} onChange={aghUser => { setAdg(null); S({ aghUser }) }} autocomplete="off" /><Input label="Password" type="password" value={f.aghPassword} onChange={aghPassword => { setAdg(null); S({ aghPassword }) }} autocomplete="off" /><div class="sm:col-span-2 flex flex-wrap gap-3 items-center"><Button busy={act.busy} onClick={() => void act.run(async () => { const r = await api('POST', '/setup/adguard-check', request(), H); setAdg(r); S({ aghUrl: r.url }) })}>Check the connection</Button>{adg && <State t="ok">Connected to version {adg.version.replace('v', '')}</State>}</div>{m.agh.notes?.map((n: string) => <p key={n} class="hint sm:col-span-2">{n}</p>)}</div>}
    <Check label="Install the recursive resolver" hint="Unbound looks names up directly, so no public DNS provider is needed. It listens only inside this machine." checked={f.resolver} onChange={resolver => S({ resolver, useResolver: resolver && !adopt })} />
    {f.resolver && adopt && f.mode === 'create' && <Check label="Use it instead of the present upstream servers" hint="Otherwise your present servers stay in use and you can switch later." checked={f.useResolver} onChange={useResolver => S({ useResolver })} />}
    {f.mode === 'join' && !f.resolver && <Notice t="warn" title="Most clusters expect a resolver on every node">Without one, this node needs its own upstream servers if the cluster uses the local resolver.</Notice>}
    {m.vipPossible && <Check label="Allow virtual addresses" hint="Installs Keepalived, so this node can take over a DNS address from another one." checked={f.failover} onChange={failover => S({ failover })} />}
    {!adopt && m.stubFix && <Check label="Free port 53 from systemd-resolved" hint="Turns off only its local listener, as AdGuard Home's documentation describes. It is restored if setup fails." checked={f.fixStub} onChange={fixStub => S({ fixStub })} />}
    {!adopt && f.mode === 'create' && <Check label="Start with the AdGuard DNS filter" hint="A general ad and tracker list. More lists are available later." checked={f.startBlocklist} onChange={startBlocklist => S({ startBlocklist })} />}
    {!adopt && <details><summary class="font-medium">Listening addresses</summary><div class="grid sm:grid-cols-2 gap-4 mt-3"><Input label="DNS address" mono hint="0.0.0.0 is needed for virtual addresses." value={f.dnsHost} onChange={dnsHost => S({ dnsHost })} /><NumberInput label="DNS port" value={f.dnsPort} onChange={dnsPort => S({ dnsPort })} /><Input label="AdGuard Home web address" mono value={f.aghWebHost} onChange={aghWebHost => S({ aghWebHost })} /><NumberInput label="AdGuard Home web port" value={f.aghWebPort} onChange={aghWebPort => S({ aghWebPort })} /></div></details>}
    <Nav ok={adopt ? !!adg : !(m.agh.present && !m.agh.container)} /></div>) }
  if (step === 'join') return box('Choose the destination DNS policy', 'The enrollment token identifies both the destination cluster and the DNS policy this node will use.', <div class="grid gap-4">
    <Notice t="off" title="Existing or independent DNS settings">
      To use an existing policy, select it when creating the token under Nodes → Add node.
      To keep this node in the same cluster with independent DNS settings, choose Adopt as a new policy when creating the token.
      Virtual addresses are configured separately for each policy.
    </Notice>
    <div><label class="block font-medium mb-1" for="tok">Enrollment token</label><textarea id="tok" class="input" rows={4} value={f.token} onInput={e => { setPrev(null); S({ token: e.currentTarget.value.replace(/\s/g, '') }) }} spellcheck={false} /></div>
    <Input label="Address of a cluster node (optional)" mono hint="Only if the addresses in the token cannot be reached from here." value={f.joinAddress} onChange={joinAddress => { setPrev(null); S({ joinAddress }) }} placeholder="192.168.0.11:8444" />
    {prev && <><Notice t="ok" title={`Verified cluster: ${prev.clusterName}`}>
      The enrollment token has been accepted. Nothing has been changed on this machine.
    </Notice>
      <Facts cols={1} items={[
        ['Destination cluster', prev.clusterName],
        ['Cluster ID', prev.clusterId],
        ['DNS policy ID', prev.policyId],
        ['Cluster members', prev.nodes.join(', ')],
        ['DNS policy', prev.policyName || 'Not reported by this cluster'],
        ['Policy enrollment', prev.newPolicy ? 'Create a separate DNS policy' : 'Join the selected existing policy'],
        ['DNS configuration', prev.newPolicy ? 'This node will seed the new policy' : 'This node will synchronize with the selected policy'],
        ['Virtual addresses', 'Managed separately for the selected DNS policy'],
      ]} />
      {prev.differences.length > 0 ? <><h2>These settings on this node will be replaced</h2>{prev.differences.map((d: Any) => <details key={d.section} class="panel px-4 py-2"><summary class="font-medium">{d.title}</summary><div class="mt-2"><Diff before={d.local} after={d.cluster} left="This node now" right="From the cluster" /></div></details>)}<Check label="Replace them with the cluster's settings" hint="A copy of the present configuration is saved first, and can be restored on the node page." checked={f.acceptReplace} onChange={acceptReplace => S({ acceptReplace })} /></> : f.agh === 'adopt' && <State t="ok">{prev.newPolicy ? 'The existing DNS configuration will seed the new policy' : 'No configuration differences were reported'}</State>}</>}
    <div class="flex flex-wrap gap-2">
      <Button disabled={act.busy} onClick={() => {
        setPrev(null)
        S({ token: '', acceptReplace: false })
      }}>Use another enrollment token</Button>
    </div>
    <Nav label={prev ? 'Continue' : 'Check token'} ok={!!f.token && (!prev || !!prev.policyId && !!prev.review && (!prev.differences.length || f.acceptReplace))} onNext={() => prev ? next() : act.run(async () => setPrev(await api('POST', '/setup/join-preview', request(), H)))} /></div>)
  return box('Check and install', 'Nothing has been changed on this machine so far.', <><Facts cols={1} items={[
    ['Cluster', f.mode === 'join' ? `Join “${prev?.clusterName}”` : `Create independent cluster “${f.clusterName}”`],
    ['DNS policy', f.mode === 'join' ? (prev?.policyName || 'Not verified') : 'Default — independent cluster'],
    ...(f.mode === 'join' ? [['Cluster ID', prev?.clusterId], ['Policy ID', prev?.policyId]] as [string,string][] : []),
    ['Policy enrollment', f.mode === 'join' ? (prev?.newPolicy ? 'Create a separate policy from this node' : 'Synchronize with the selected existing policy') : 'Create the initial DNS policy'],
    ['This node', `${f.nodeName} at ${f.address}`], ['AdGuard Home', f.agh === 'adopt' ? `Keep the one at ${f.aghUrl}` : `Install, web page on port ${f.aghWebPort}`], ['DNS', f.agh === 'adopt' ? 'Listening addresses stay as they are' : `${f.dnsHost}, port ${f.dnsPort}`], ['Recursive resolver', !f.resolver ? 'Not installed' : f.useResolver || f.mode === 'join' ? 'Unbound on 127.0.0.1, port 5335' : 'Installed, not used yet'],
    ['Virtual addresses', f.failover && m.vipPossible ? 'Prepared. You add addresses later' : 'Not on this node'], ...(m.stubFix && f.agh === 'fresh' ? [['systemd-resolved', f.fixStub ? 'Local listener turned off' : 'Unchanged'] as [string, string]] : []), ['Ports to allow', 'TCP 8443 for this interface, TCP 8444 between nodes, port 53 for DNS']]} />
    <p class="hint mt-4 flex gap-2"><Icon n="ok" class="mt-1" />Before enrollment, setup attempts to undo reversible changes. If membership may have committed, it preserves the identity for recovery.</p><Nav label={f.mode === 'create' ? 'Create independent cluster' : 'Join selected cluster and policy'} ok={f.mode === 'create' || !!prev?.policyId && !!prev.review && (!prev.differences.length || f.acceptReplace)} onNext={() => act.run(async () => {
      if (f.mode === 'join') {
        const current = await api<Any>('POST', '/setup/join-preview', request(), H)
        if (!prev || current.review !== prev.review || current.clusterId !== prev.clusterId || current.policyId !== prev.policyId || current.clusterName !== prev.clusterName ||
            current.policyName !== prev.policyName ||
            current.newPolicy !== prev.newPolicy ||
            current.revision !== prev.revision ||
            JSON.stringify(current.differences) !== JSON.stringify(prev.differences)) {
          setPrev(current)
          S({ acceptReplace: false })
          setStep('join')
          throw new Error('The destination policy or configuration changed. Review it again before installing.')
        }
      }
      await api('POST', '/setup/run', { ...request(), confirmCreate: f.mode === 'create' }, H)
      setProg(null)
      setStep('run')
    })} /></>)
}
