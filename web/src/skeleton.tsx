import { useEffect, useState } from 'preact/hooks'

export type SkeletonKind =
  'dashboard' | 'cluster' | 'table' | 'form' |
  'updates' | 'chart' | 'log' | 'detail' | 'section'

const routeKinds: Record<string, SkeletonKind> = {
  '/': 'dashboard',
  '/cluster': 'cluster',
  '/nodes': 'table',
  '/queries': 'table',
  '/records': 'table',
  '/filtering': 'table',
  '/clients': 'table',
  '/security': 'table',
  '/resolvers': 'form',
  '/networks': 'table',
  '/vips': 'table',
  '/diagnostics': 'detail',
  '/history': 'log',
  '/backups': 'table',
  '/updates': 'updates',
  '/settings': 'form',
  '/policies': 'table',
  '/sync': 'table',
}

export function skeletonKind(path: string): SkeletonKind {
  if (path.startsWith('/nodes/')) return 'detail'
  return routeKinds[path] ?? 'section'
}

function Bar({ width = '100%', height = 12 }: {
  width?: string
  height?: number
}) {
  return <span
    class="agcm-skeleton-bar"
    style={{ width, height }}
  />
}

function Lines({ count = 3 }: { count?: number }) {
  return <div class="grid gap-3">
    {Array.from({ length: count }, (_, i) =>
      <Bar key={i} width={['72%', '94%', '56%'][i % 3]} />
    )}
  </div>
}

function Metrics({ count = 4 }: { count?: number }) {
  return <div class="agcm-skeleton-metrics">
    {Array.from({ length: count }, (_, i) =>
      <div key={i} class="panel p-4 grid gap-3">
        <Bar width="62%" height={12} />
        <Bar width="48%" height={30} />
        <Bar width="78%" height={10} />
      </div>
    )}
  </div>
}

function TableRows({ rows = 5, columns = 5 }: {
  rows?: number
  columns?: number
}) {
  const template = `repeat(${columns}, minmax(0, 1fr))`
  return <div class="panel overflow-hidden">
    <div class="agcm-skeleton-table-head" style={{ gridTemplateColumns: template }}>
      {Array.from({ length: columns }, (_, i) =>
        <Bar key={i} width="65%" height={11} />
      )}
    </div>
    {Array.from({ length: rows }, (_, row) =>
      <div key={row} class="agcm-skeleton-table-row"
        style={{ gridTemplateColumns: template }}>
        {Array.from({ length: columns }, (_, col) =>
          <Bar key={col}
            width={['82%', '64%', '91%', '53%'][(row + col) % 4]}
            height={13} />
        )}
      </div>
    )}
  </div>
}

function Chart() {
  const heights = [32, 48, 40, 72, 56, 84, 65, 90, 70, 52, 77, 63]
  return <div class="panel p-5 grid gap-4">
    <Bar width="38%" height={16} />
    <div class="agcm-skeleton-chart">
      {heights.map((height, i) =>
        <div key={i} class="agcm-skeleton-bar"
          style={{ height: `${height}%`, flex: 1 }} />
      )}
    </div>
    <div class="flex justify-between gap-4">
      {[0, 1, 2, 3].map(i => <Bar key={i} width="12%" height={10} />)}
    </div>
  </div>
}

function FormFields({ count = 6 }: { count?: number }) {
  return <div class="panel p-5 grid gap-5">
    <Bar width="34%" height={17} />
    <div class="agcm-skeleton-fields">
      {Array.from({ length: count }, (_, i) =>
        <div key={i} class="grid gap-2">
          <Bar width="46%" height={12} />
          <Bar height={36} />
          <Bar width="72%" height={9} />
        </div>
      )}
    </div>
    <Bar width="90px" height={36} />
  </div>
}

function ClusterNodes() {
  return <div class="panel p-5 grid gap-4">
    <Bar width="32%" height={16} />
    {[0, 1, 2].map(i =>
      <div key={i} class="agcm-skeleton-node">
        <Bar width="34px" height={34} />
        <div class="flex-1 min-w-0 grid gap-2">
          <Bar width="45%" height={14} />
          <Bar width="70%" height={10} />
        </div>
        <Bar width="72px" height={18} />
      </div>
    )}
  </div>
}

function Layout({ kind }: { kind: SkeletonKind }) {
  switch (kind) {
    case 'dashboard':
      return <>
        <Metrics />
        <ClusterNodes />
        <TableRows rows={4} columns={4} />
        <TableRows rows={2} columns={6} />
      </>
    case 'cluster':
      return <>
        <Metrics count={3} />
        <ClusterNodes />
      </>
    case 'updates':
      return <>
        <div class="panel p-5 flex gap-4 items-center">
          <Bar width="48px" height={48} />
          <div class="flex-1 grid gap-3">
            <Bar width="48%" height={22} />
            <Bar width="82%" />
          </div>
        </div>
        <div class="flex gap-3">
          {[0, 1, 2].map(i =>
            <Bar key={i} width="110px" height={34} />
          )}
        </div>
        <FormFields count={3} />
      </>
    case 'form':
      return <>
        <FormFields />
        <FormFields count={3} />
      </>
    case 'chart':
      return <Chart />
    case 'log':
      return <TableRows rows={8} columns={3} />
    case 'detail':
      return <>
        <Metrics count={3} />
        <FormFields count={4} />
      </>
    case 'table':
      return <TableRows />
    default:
      return <div class="grid gap-3 p-5">
        <Lines />
      </div>
  }
}

export function LoadingSkeleton({
  kind = 'section',
  label = 'Loading content',
}: {
  kind?: SkeletonKind
  label?: string
}) {
  const [visible, setVisible] = useState(false)

  useEffect(() => {
    const timer = window.setTimeout(() => setVisible(true), 150)
    return () => window.clearTimeout(timer)
  }, [])

  return <div class="agcm-loading" aria-busy="true">
    <span class="sr-only" role="status">{label}</span>
    <div aria-hidden="true"
      class="agcm-skeleton-layout"
      style={{ visibility: visible ? 'visible' : 'hidden' }}>
      <Layout kind={kind} />
    </div>
  </div>
}

export function StartupSkeleton() {
  return <main class="min-h-dvh lg:grid lg:grid-cols-[14.5rem_minmax(0,1fr)]">
    <aside aria-hidden="true" class="hidden lg:block bg-side p-5">
      <div class="flex items-center gap-3 mb-8">
        <img src="/icon.svg" alt="" width={36} height={36} />
        <span class="text-white font-bold leading-tight">
          AdGuard<br />Cluster Manager
        </span>
      </div>
      <div class="grid gap-5 agcm-skeleton-sidebar">
        {Array.from({ length: 12 }, (_, i) =>
          <Bar key={i} width={`${64 + (i % 3) * 12}%`} height={16} />
        )}
      </div>
    </aside>
    <div class="min-w-0">
      <header class="h-14 bg-surface border-b border-line px-4 lg:px-8 flex items-center">
        <span class="font-semibold">AdGuard Cluster Manager</span>
      </header>
      <div class="px-4 lg:px-8 py-7 max-w-[100rem] mx-auto">
        <div aria-hidden="true" class="mb-6">
          <Bar width="180px" height={28} />
        </div>
        <LoadingSkeleton kind={skeletonKind(location.pathname)}
          label="Loading AdGuard Cluster Manager" />
      </div>
    </div>
  </main>
}
