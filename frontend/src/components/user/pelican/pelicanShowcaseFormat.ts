// Keep enough room for the model name and reasoning badge on narrow screens.
export const CARD_WIDTH = 'min-w-[min(16rem,92%)] w-[59.5%] shrink-0 sm:w-[calc((100%-1.25rem)/2*0.7)] lg:w-[calc((100%-2.5rem)/3*0.7)] 2xl:w-[calc((100%-3.75rem)/4*0.7)]'

/** Lazily loaded HTML of one gallery item; `invalid` means the output holds no HTML/SVG. */
export interface PelicanBody {
  status: 'loading' | 'ready' | 'invalid' | 'error'
  html: string
}

type Translate = (key: string, named: Record<string, unknown>) => string

const EFFORTS = new Set(['minimal', 'low', 'medium', 'high', 'xhigh'])

export function pelicanEffortLabel(t: Translate, effort?: string): string {
  const key = (effort || '').trim().toLowerCase()
  if (!EFFORTS.has(key)) return ''
  return t('pelicanShowcase.reasoning', { effort: t(`pelicanShowcase.efforts.${key}`, {}) })
}

export function pelicanDurationLabel(t: Translate, latencyMs?: number): string {
  if (typeof latencyMs !== 'number' || !Number.isFinite(latencyMs) || latencyMs <= 0) return '—'
  return t('pelicanShowcase.duration', { seconds: (latencyMs / 1000).toFixed(1) })
}
