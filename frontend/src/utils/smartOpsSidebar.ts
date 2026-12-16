interface SidebarEntry {
  path: string
  children?: SidebarEntry[]
}

// All QQ workspaces share a single entry in both the sidebar and the tab strip.
export function smartOpsMenuPath(path: string): string {
  return path.startsWith('/admin/qqbot/') ? '/admin/qqbot/overview' : path.replace(/\/$/, '')
}

// Apply presentation preferences after feature gates so showing an entry never
// overrides its feature's enablement conditions. Other menu groups are untouched.
export function filterSmartOpsSidebar<T extends SidebarEntry>(items: T[], hiddenPaths: readonly string[]): T[] {
  return items.flatMap(item => {
    if (item.path !== '/admin/smart-ops' || !item.children) return [item]
    const children = item.children.filter(child => !hiddenPaths.includes(child.path))
    return children.length ? [{ ...item, children }] : []
  })
}
