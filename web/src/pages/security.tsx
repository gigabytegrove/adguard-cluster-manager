import { Any, num, useApi, go, useLocation } from '../lib'
import { Data, Facts, Link, Missing, Notice, Page, Section, State, Tabs } from '../ui'
import { EventTable } from './overview'

export function Security() {
  const tab=useLocation().query.get('tab')==='events'?'events':'protection'
  const ev = useApi<Any>('/events?class=security', ['event'], 60000)
  const nodes = useApi<Any[]>('/nodes', ['status'], 30000)
  const cfg = useApi<Any>('/config', ['config'])
  const set = useApi<Any>('/settings', ['settings'])
  const f = useApi<Any>('/filters', ['sync'])
  const names = Object.fromEntries((nodes.data ?? []).map(n => [n.id, n.name]))
  return <Page title="Security" about="Threat blocking and signs of unusual DNS use. The analysis runs on your nodes, and nothing is sent elsewhere.">
    <Tabs tabs={[['protection','Protection'],['events','Events']]} value={tab} onChange={t=>go('/security?tab='+t,true)}/>
    <Data q={cfg}>{c => {
      const urls: string[] = c.sections.blocklists?.value.filter((l: Any) => l.enabled).map((l: Any) => l.url) ?? [], pre = f.data?.presets ?? []
      const has = (k: string[]) => pre.filter((p: Any) => urls.includes(p.url) && k.includes(p.category)).map((p: Any) => p.name)
      const threat = has(['malware', 'phishing']), res = c.sections.resolver?.value, st = set.data?.settings
      const live = (nodes.data ?? []).filter(n => n.online && n.live.resolver.managed)
      const row = (ok: boolean, yes: any, no: any) => <State t={ok ? 'ok' : 'off'}>{ok ? yes : no}</State>
      return <>
        {!c.sections.protection?.value.enabled && <Notice t="bad" title="Protection is switched off on all nodes in this policy"><Link to="/filtering">Open filtering</Link></Notice>}
        {tab==='protection' && <Section title="Protection in use"><Facts items={[
          ['Threat lists', threat.length ? row(true, threat.join(', '), '') : <Link to="/filtering">none, choose from presets</Link>], ['Ad and tracker lists', row(has(['ads']).length > 0, has(['ads']).join(', '), 'none from the presets')], ['Device telemetry lists', row(has(['iot']).length > 0, has(['iot']).join(', '), 'none')], ['Bypass blocking list', row(has(['bypass']).length > 0, 'on', 'not used')],
          ['DNSSEC validation', row(res?.dnssec, 'on', 'off')], ['Rebinding protection', row(res?.rebindProtection, 'on', 'off')], ['Tunnel detection', row(st?.tunnelDetection, 'on', 'off')], ['Encrypted DNS lookups', row(st?.bypassDetection, 'reported', 'not reported')],
          ['DNSSEC failures since start', live.length ? num(live.reduce((a, n) => a + n.live.resolver.stats.bogus, 0)) : 'no managed resolver'], ['Online threat check', row(c.sections.safety?.value.safebrowsing, 'on, uses AdGuard servers', 'off')]]} />
          <p class="mt-3"><Link to="/settings?tab=security">Detection settings</Link></p></Section>}
        {tab==='events' && <Section title="Events" flush><Data q={ev}>{d => <><Missing items={d.missing} /><EventTable items={d.items} names={names} empty="No threats, tunnels, bypass attempts or DNSSEC failures were seen." /></>}</Data></Section>}
        {tab==='protection' && <Section title="What this cannot see"><p class="max-w-[46rem]">DNS filtering stops connections that begin with a lookup here. It does not see malware that uses fixed IP addresses, devices that use another DNS server or a VPN, or what happens inside an encrypted connection. Tunnel detection is an estimate and can flag content networks or security tools. To stop devices from using other DNS servers, block outgoing ports 53 and 853 in your router.</p></Section>}
      </>
    }}</Data>
  </Page>
}

