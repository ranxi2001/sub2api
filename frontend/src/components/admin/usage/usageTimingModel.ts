import type { AdminUsageLog, UsageTransportTiming } from '@/types'

export interface UsageTimingLabels {
  edgeShort: string
  edgeFull: string
  readShort: string
  readFull: string
  dispatchShort: string
  dispatchFull: string
  connectShort: string
  connectFull: string
  writeFull: string
  ttfbShort: string
  ttfbFull: string
  stream: string
  writebackShort: string
  writebackFull: string
  clientToSite: string
  segClientToSite: string
  siteDispatchShort: string
  connectionReused: string
  upstreamBracket: (time: string, pct: string) => string
  tokenIn: string
  tokenOut: string
  tokenCacheRead: string
  tokenCacheWrite: string
}

export interface TimingPhases {
  edge: number
  bodyRead: number
  clientInbound: number
  dispatch: number
  connect: number
  write: number
  ttfb: number
  upstreamTotal: number
  streamGen: number
  writeback: number
  timelineTotal: number
}

export interface BarColumnItem {
  key: string
  groupKey: string
  hopGroup: 'client' | 'dispatch' | 'upstream'
  shortLabel: string
  fullLabel: string
  ms: number
  pct: number
  hatched: boolean
  isBottleneck: boolean
  extraHint?: string
  fill: string
  valueFill: string
  x: number
  cx: number
  y: number
  width: number
}

export interface BarGroupBracket {
  key: string
  x1: number
  x2: number
  label: string
  accent: boolean
}

export interface WaterfallRowItem {
  key: string
  groupKey: string
  label: string
  inlineNote?: string
  startMs: number
  ms: number
  leftPct: number
  widthPct: number
  pct: number
  color: string
}

export interface DonutItem {
  key: string
  label: string
  raw: number
  formatted: string
  pct: number
  color: string
}

export interface DonutArc extends DonutItem {
  dashLength: number
  dashOffset: number
}

export function formatTransportMs(ms: number | null | undefined): string {
  if (ms == null) return '—'
  if (ms < 1000) return `${ms}ms`
  if (ms < 60_000) return `${(ms / 1000).toFixed(2)}s`
  const sec = Math.round(ms / 1000)
  return `${Math.floor(sec / 60)}m ${sec % 60}s`
}

export function formatTransportBytes(bytes: number | null | undefined): string {
  if (bytes == null) return '—'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`
}

export function formatCompactTokens(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`
  if (n >= 10_000) return `${(n / 1000).toFixed(1)}K`
  return n.toLocaleString()
}

export function roundedTopRectPath(x: number, y: number, w: number, h: number, r: number): string {
  const rad = Math.min(r, w / 2, h)
  return `M${x} ${y + rad} a${rad} ${rad} 0 0 1 ${rad} ${-rad} h${w - rad * 2} a${rad} ${rad} 0 0 1 ${rad} ${rad} v${h - rad} h${-w} Z`
}

export function buildConnectBreakdown(timing: UsageTransportTiming | null | undefined): string {
  if (!timing) return ''
  const parts: string[] = []
  if (timing.upstream_dns_ms != null) parts.push(`DNS ${formatTransportMs(timing.upstream_dns_ms)}`)
  if (timing.upstream_tcp_ms != null) parts.push(`TCP ${formatTransportMs(timing.upstream_tcp_ms)}`)
  if (timing.upstream_tls_ms != null) parts.push(`TLS ${formatTransportMs(timing.upstream_tls_ms)}`)
  return parts.join(' · ')
}

export function computeTimingPhases(
  timing: UsageTransportTiming,
  dispatchMs: number | null,
  serverDurationMs: number | null
): TimingPhases {
  const edge = timing.edge_to_origin_ms ?? 0
  const bodyRead = timing.client_body_read_ms ?? 0
  const dispatch = dispatchMs ?? 0
  const connect = timing.upstream_connect_ms ?? 0
  const write = timing.upstream_write_ms ?? 0
  const ttfb = timing.upstream_ttfb_ms ?? 0
  const upstreamTotal = timing.upstream_duration_ms ?? 0
  const streamGen = Math.max(0, upstreamTotal - connect - write - ttfb)
  const writeback = timing.site_to_client_ms ?? 0
  const clientInbound = edge + bodyRead
  const timelineTotal = Math.max(
    1,
    edge + bodyRead + dispatch + Math.max(upstreamTotal, connect + write + ttfb + streamGen),
    serverDurationMs ?? 0
  )
  return { edge, bodyRead, clientInbound, dispatch, connect, write, ttfb, upstreamTotal, streamGen, writeback, timelineTotal }
}

function resolveBottleneck(p: TimingPhases): { stageKey: string; groupKey: string } {
  const list = [
    { key: 'stream', group: 'stream', ms: p.streamGen },
    { key: 'ttfb', group: 'ttfb', ms: p.ttfb },
    { key: 'connect', group: 'connect', ms: p.connect },
    { key: 'edge', group: 'client', ms: p.edge },
    { key: 'bodyRead', group: 'client', ms: p.bodyRead },
    { key: 'dispatch', group: 'dispatch', ms: p.dispatch },
    { key: 'writeback', group: 'client', ms: p.writeback }
  ]
  const top = list.reduce((best, cur) => (cur.ms > best.ms ? cur : best), list[0])
  return { stageKey: top.key, groupKey: top.group }
}

function stageTone(stageKey: string, bottleneckStage: string): { fill: string; valueFill: string } {
  if (stageKey === bottleneckStage) return { fill: 'var(--ud-accent-strong)', valueFill: 'var(--ud-accent-strong)' }
  if (stageKey === 'ttfb' || stageKey === 'stream') return { fill: 'var(--ud-accent-soft)', valueFill: 'var(--ud-accent-text)' }
  if (stageKey === 'connect' || stageKey === 'dispatch' || stageKey === 'writeback') return { fill: 'var(--ud-bar-2)', valueFill: 'var(--ud-ink-sub)' }
  return { fill: 'var(--ud-bar-1)', valueFill: 'var(--ud-ink-sub)' }
}

function groupTone(groupKey: string, bottleneckGroup: string): string {
  if (groupKey === bottleneckGroup) return 'var(--ud-accent-strong)'
  if (groupKey === 'ttfb' || groupKey === 'stream') return 'var(--ud-accent-soft)'
  if (groupKey === 'connect' || groupKey === 'dispatch') return 'var(--ud-bar-3)'
  return 'var(--ud-bar-1)'
}

function resolveLogMaxMs(p: TimingPhases): number {
  const peak = Math.max(p.edge, p.bodyRead, p.dispatch, p.connect, p.write, p.ttfb, p.streamGen, p.writeback, 1000)
  if (peak <= 5000) return 5000
  if (peak <= 10_000) return 10_000
  if (peak <= 30_000) return 30_000
  if (peak <= 60_000) return 60_000
  return Math.ceil(peak / 10_000) * 10_000
}

function msToBarY(ms: number, logMaxMs: number): number {
  if (ms <= 0) return 188
  const ratio = Math.log10(ms + 1) / Math.log10(logMaxMs + 1)
  return Math.round(188 - Math.max(0.06, Math.min(1, ratio)) * 164)
}

export function buildBarChartLayout(
  timing: UsageTransportTiming,
  p: TimingPhases,
  dispatchMs: number | null,
  labels: UsageTimingLabels
) {
  const { stageKey: bottleneckStage, groupKey: bottleneckGroup } = resolveBottleneck(p)
  const logMaxMs = resolveLogMaxMs(p)
  const yTicks = [0, 10, 100, 1000, logMaxMs].map((ms) => ({ ms, y: msToBarY(ms, logMaxMs), label: formatTransportMs(ms) }))
  const connectNote = buildConnectBreakdown(timing) || undefined

  const raw: Array<Omit<BarColumnItem, 'x' | 'cx' | 'y' | 'width' | 'fill' | 'valueFill' | 'isBottleneck'>> = []
  const add = (
    key: string,
    groupKey: string,
    hopGroup: 'client' | 'dispatch' | 'upstream',
    shortLabel: string,
    fullLabel: string,
    ms: number,
    hatched = false,
    extraHint?: string
  ) => raw.push({ key, groupKey, hopGroup, shortLabel, fullLabel, ms, pct: (ms / p.timelineTotal) * 100, hatched, extraHint })

  if (timing.edge_to_origin_ms != null) add('edge', 'client', 'client', labels.edgeShort, labels.edgeFull, p.edge)
  if (timing.client_body_read_ms != null) add('bodyRead', 'client', 'client', labels.readShort, labels.readFull, p.bodyRead)
  if (dispatchMs != null) add('dispatch', 'dispatch', 'dispatch', labels.dispatchShort, labels.dispatchFull, p.dispatch)
  if (timing.upstream_connect_ms != null) {
    add('connect', 'connect', 'upstream', labels.connectShort, labels.connectFull, p.connect, p.connect === 0 && Boolean(timing.upstream_reused), connectNote)
  }
  if (timing.upstream_ttfb_ms != null) add('ttfb', 'ttfb', 'upstream', labels.ttfbShort, labels.ttfbFull, p.ttfb)
  if (p.streamGen > 0) add('stream', 'stream', 'upstream', labels.stream, labels.stream, p.streamGen)
  if (timing.site_to_client_ms != null) add('writeback', 'client', 'upstream', labels.writebackShort, labels.writebackFull, p.writeback)

  const slotWidth = 524 / Math.max(1, raw.length)
  const barWidth = Math.min(42, Math.max(26, slotWidth * 0.56))
  const columns: BarColumnItem[] = raw.map((item, idx) => {
    const cx = 56 + slotWidth * (idx + 0.5)
    const tone = stageTone(item.key, bottleneckStage)
    return { ...item, x: cx - barWidth / 2, cx, y: msToBarY(item.ms, logMaxMs), width: barWidth, ...tone, isBottleneck: item.key === bottleneckStage }
  })

  const dividers: number[] = []
  const ranges: Record<'client' | 'dispatch' | 'upstream', { x1: number; x2: number } | null> = { client: null, dispatch: null, upstream: null }
  columns.forEach((col, i) => {
    if (i > 0 && col.hopGroup !== columns[i - 1].hopGroup) dividers.push(Math.round((columns[i - 1].cx + col.cx) / 2))
    const cur = ranges[col.hopGroup]
    if (!cur) ranges[col.hopGroup] = { x1: col.x - 4, x2: col.x + col.width + 4 }
    else cur.x2 = col.x + col.width + 4
  })

  const brackets: BarGroupBracket[] = []
  if (ranges.client) brackets.push({ key: 'client', ...ranges.client, label: `${labels.segClientToSite} · ${formatTransportMs(p.clientInbound)}`, accent: bottleneckGroup === 'client' })
  if (ranges.dispatch) brackets.push({ key: 'dispatch', ...ranges.dispatch, label: `${labels.siteDispatchShort} ${formatTransportMs(p.dispatch)}`, accent: bottleneckGroup === 'dispatch' })
  if (ranges.upstream) {
    const upPct = Math.min(100, (p.upstreamTotal / p.timelineTotal) * 100)
    brackets.push({ key: 'upstream', ...ranges.upstream, label: labels.upstreamBracket(formatTransportMs(p.upstreamTotal), upPct.toFixed(1)), accent: bottleneckGroup === 'stream' || bottleneckGroup === 'ttfb' || bottleneckGroup === 'connect' })
  }
  return { yTicks, columns, dividers, brackets, bottleneckStage, bottleneckGroup }
}

export function buildWaterfallLayout(
  timing: UsageTransportTiming,
  p: TimingPhases,
  dispatchMs: number | null,
  serverFirstTokenMs: number | null,
  labels: UsageTimingLabels
) {
  const { stageKey: bottleneckStage } = resolveBottleneck(p)
  const axisTicks = [0, 25, 50, 75, 100].map((pct) => ({ pct, label: pct === 0 ? '0ms' : formatTransportMs(Math.round((p.timelineTotal * pct) / 100)) }))
  const rawTtft = serverFirstTokenMs != null && serverFirstTokenMs > 0 ? ((p.edge + serverFirstTokenMs) / p.timelineTotal) * 100 : null
  const ttftMarkerPct = rawTtft != null && rawTtft > 1 && rawTtft < 99 ? rawTtft : null
  const connectNote = buildConnectBreakdown(timing) || (timing.upstream_reused ? labels.connectionReused : undefined)

  const rows: WaterfallRowItem[] = []
  let cursor = 0
  const push = (key: string, groupKey: string, label: string, startMs: number, ms: number, inlineNote?: string) => {
    const leftPct = Math.min(97, Math.max(0, (startMs / p.timelineTotal) * 100))
    const widthPct = Math.min(100 - leftPct, Math.max(0.8, (ms / p.timelineTotal) * 100))
    rows.push({ key, groupKey, label, inlineNote, startMs, ms, leftPct, widthPct, pct: (ms / p.timelineTotal) * 100, color: stageTone(key, bottleneckStage).fill })
  }

  if (timing.edge_to_origin_ms != null) { push('edge', 'client', labels.edgeFull, cursor, p.edge); cursor += p.edge }
  if (timing.client_body_read_ms != null) { push('bodyRead', 'client', labels.readFull, cursor, p.bodyRead); cursor += p.bodyRead }
  if (dispatchMs != null) { push('dispatch', 'dispatch', labels.dispatchFull, cursor, p.dispatch); cursor += p.dispatch }
  if (timing.upstream_connect_ms != null) { push('connect', 'connect', labels.connectFull, cursor, p.connect, connectNote); cursor += p.connect }
  if (timing.upstream_write_ms != null && p.write > 0) { push('write', 'ttfb', labels.writeFull, cursor, p.write); cursor += p.write }
  if (timing.upstream_ttfb_ms != null) { push('ttfb', 'ttfb', labels.ttfbFull, cursor, p.ttfb); cursor += p.ttfb }
  if (p.streamGen > 0) { push('stream', 'stream', labels.stream, cursor, p.streamGen); cursor += p.streamGen }
  if (timing.site_to_client_ms != null) push('writeback', 'client', labels.writebackFull, Math.max(0, p.timelineTotal - p.writeback), p.writeback)
  return { axisTicks, ttftMarkerPct, rows }
}

export function buildLatencyDonutItems(p: TimingPhases, labels: UsageTimingLabels): DonutItem[] {
  const { groupKey: bottleneckGroup } = resolveBottleneck(p)
  const list = [
    { key: 'stream', label: labels.stream, raw: p.streamGen, color: groupTone('stream', bottleneckGroup) },
    { key: 'ttfb', label: labels.ttfbShort, raw: p.write + p.ttfb, color: groupTone('ttfb', bottleneckGroup) },
    { key: 'connect', label: labels.connectShort, raw: p.connect, color: groupTone('connect', bottleneckGroup) },
    { key: 'client', label: labels.clientToSite, raw: p.clientInbound + p.writeback, color: groupTone('client', bottleneckGroup) },
    { key: 'dispatch', label: labels.dispatchShort, raw: p.dispatch, color: groupTone('dispatch', bottleneckGroup) }
  ].filter((i) => i.raw > 0).sort((a, b) => b.raw - a.raw)

  const sum = list.reduce((acc, i) => acc + i.raw, 0)
  return sum <= 0 ? [] : list.map((i) => ({ ...i, formatted: formatTransportMs(i.raw), pct: (i.raw / sum) * 100 }))
}

export function buildTokenDonutItems(record: AdminUsageLog, labels: UsageTimingLabels): DonutItem[] {
  const list = [
    { key: 'cacheRead', label: labels.tokenCacheRead, raw: record.cache_read_tokens ?? 0, color: 'var(--ud-accent-strong)' },
    { key: 'cacheWrite', label: labels.tokenCacheWrite, raw: record.cache_creation_tokens ?? 0, color: 'var(--ud-accent-soft)' },
    { key: 'out', label: labels.tokenOut, raw: record.output_tokens ?? 0, color: 'var(--ud-bar-3)' },
    { key: 'in', label: labels.tokenIn, raw: record.input_tokens ?? 0, color: 'var(--ud-bar-1)' }
  ].filter((i) => i.raw > 0)

  const sum = list.reduce((acc, i) => acc + i.raw, 0)
  return sum <= 0 ? [] : list.map((i) => ({ ...i, formatted: i.raw.toLocaleString(), pct: (i.raw / sum) * 100 }))
}

export function buildDonutArcs(items: DonutItem[], radius: number): DonutArc[] {
  const circumference = 2 * Math.PI * radius
  const gap = items.length > 1 ? 2.5 : 0
  let offset = 0
  return items.map((item) => {
    const rawLen = (item.pct / 100) * circumference
    const arc: DonutArc = { ...item, dashLength: Math.max(2, rawLen - gap), dashOffset: offset }
    offset += rawLen
    return arc
  })
}
