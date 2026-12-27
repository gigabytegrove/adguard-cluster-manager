// Exact IPv4 CIDR matching. VLAN IDs and fixed node addresses are administrative
// configuration, not values that can safely be inferred from an IP address.
export function ipv4(s: string): number | null {
  const parts = (s || '').split('.')
  return parts.length === 4 && parts.every(x => /^\d{1,3}$/.test(x) && Number(x) < 256)
    ? parts.reduce((v,x) => v * 256 + Number(x), 0) : null
}
export function canonicalIPv4CIDR(s: string): string {
  const [address, raw, extra] = s.split('/')
  const n = ipv4(address)
  if (n === null || extra !== undefined || !/^\d{1,2}$/.test(raw || '')) return ''
  const bits = Number(raw)
  if (bits < 1 || bits > 32) return ''
  const size = 2 ** (32 - bits), base = Math.floor(n / size) * size
  return [24,16,8,0].map(shift => (base >>> shift) & 255).join('.') + '/' + bits
}
export function containsIPv4(cidr: string, address: string): boolean {
  const n = ipv4(address), [base, raw] = cidr.split('/')
  const b = ipv4(base), bits = Number(raw)
  if (n === null || b === null || !/^\d{1,2}$/.test(raw || '') || bits < 1 || bits > 32) return false
  const size = 2 ** (32 - bits)
  return Math.floor(n / size) === Math.floor(b / size)
}
