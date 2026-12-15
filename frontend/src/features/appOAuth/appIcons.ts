export const groups = {
  ai: ['sparkles', 'brain', 'lightbulb', 'cpu', 'bolt', 'beaker', 'mcp', 'fire'],
  chat: ['chat', 'chatBubble', 'mail', 'users', 'user', 'bell', 'inbox', 'globe'],
  office: ['document', 'book', 'clipboard', 'calendar', 'calculator', 'chart', 'trendingUp', 'edit'],
  dev: ['terminal', 'server', 'database', 'cloud', 'key', 'shield', 'lock', 'monitorPulse'],
  general: ['grid', 'cube', 'gift', 'trophy', 'home', 'sun', 'moon', 'play']
} as const
const names = Object.values(groups).flat()
export const colors = ['#0f766e', '#2563eb', '#7c3aed', '#db2777', '#ea580c', '#475569']
export const uploadPrefix = 'data:' + 'image/webp;base64,'

export function builtin(value: string) {
  const [kind, id, color, extra] = value.split(':', 4)
  if (kind !== 'builtin' || extra !== undefined || !colors.includes(color)) return
  const name = names.find(n => n === id)
  if (name) return { name, color }
}

export function isIconURL(value: string) {
  if (!/^https:\/\/[^/?#]+/i.test(value) || /[\s\\#]/.test(value) || new TextEncoder().encode(value).length > 2048) return false
  try {
    const url = new URL(value)
    return !!url.hostname && !url.username && !url.password && !value.split('/')[2].includes('@')
  } catch { return false }
}

export async function convertIcon(file: File) {
  if (!['image/png', 'image/jpeg', 'image/webp'].includes(file.type) || file.size > 2 * 1024 * 1024) throw new Error('invalid file')
  const image = await createImageBitmap(file)
  try {
    const scale = Math.min(1, 256 / Math.max(image.width, image.height))
    const canvas = document.createElement('canvas')
    canvas.width = Math.max(1, Math.round(image.width * scale))
    canvas.height = Math.max(1, Math.round(image.height * scale))
    const context = canvas.getContext('2d')
    if (!context) throw new Error('canvas unavailable')
    context.drawImage(image, 0, 0, canvas.width, canvas.height)
    const data = canvas.toDataURL('image/webp', 0.82)
    if (!data.startsWith(uploadPrefix) || atob(data.slice(uploadPrefix.length)).length > 100 * 1024) throw new Error('invalid output')
    return data
  } finally { image.close() }
}
