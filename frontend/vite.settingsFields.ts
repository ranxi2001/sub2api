import { readFileSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { createHash } from 'node:crypto'
import { normalizePath, type Plugin } from 'vite'
import { parse, type SFCTemplateBlock } from 'vue/compiler-sfc'
import type { SettingsField } from 'virtual:settings-fields'

type Node = NonNullable<SFCTemplateBlock['ast']>['children'][number]
type Element = Extract<Node, { type: 1 }>
type Scope = { tab: string; section?: string }

// Only static copy from the template. Never evaluate bindings or read form data.
function copy(node: Element, prefix?: string): SettingsField['label'] | undefined {
  for (const child of node.children) {
    if (child.type === 2 && child.content.trim().length > 1) return [child.content.trim(), child.content.trim()]
    if (child.type === 1 && child.tag === 'span') {
      const nested = copy(child, prefix)
      if (nested) return nested
    }
    if (child.type !== 5) continue
    const expression = child.content.loc.source.trim()
    const key = expression.match(/^t\(\s*['"]([\w.-]+)['"]/)
    if (key) return key[1]
    const suffix = expression.match(/^t\(`\$\{prefix\}\.([\w.]+)`/)
    if (prefix && suffix) return prefix + '.' + suffix[1]
    const pair = expression.match(/^(?:text|localText)\(\s*['"]([^'"]+)['"],\s*['"]([^'"]+)['"]/)
    if (pair) return [pair[1], pair[2]]
  }
}

// Generate the search catalogue and the matching DOM markers in the same pass.
// The browser can search before visiting Settings without loading the form.
export function settingsFields(): Plugin {
  const moduleId = 'virtual:settings-fields'
  const files = new Map<string, string>()
  const fields: SettingsField[] = []
  const ids = new Set<string>()

  function read(file: string, parent: Scope) {
    file = normalizePath(file)
    if (files.has(file)) return
    const source = readFileSync(file, 'utf8')
    files.set(file, source)
    const { template, scriptSetup } = parse(source, { filename: file }).descriptor
    if (!template?.ast) return
    const script = scriptSetup?.content ?? ''
    const prefix = script.match(/\bprefix\s*=\s*['"]([\w.]+)['"]/)?.[1]
    const imports = new Map<string, string>()
    const components = script.matchAll(/import\s+(\w+)\s+from\s+['"]([@.][^'"]+\.vue)['"]/g)
    for (const [, name, path] of Array.from(components)) {
      imports.set(name, path.startsWith('@/') ? resolve(__dirname, 'src', path.slice(2)) : resolve(dirname(file), path))
    }
    let code = ''
    let offset = 0
    function visit(node: Node, scope: Scope, hint?: Element) {
      if (node.type !== 1 || /^(teleport|.*Dialog|.*Modal)$/i.test(node.tag)) return
      const show = node.props.find(p => p.type === 7 && (p.name === 'show' || p.name === 'if'))
      const tab = show?.type === 7 && show.exp?.loc.source.match(/activeTab === '([a-z]+)'/)?.[1]
      if (tab) scope = { tab }
      if (scope.tab) {
        const css = node.props.find(p => p.type === 6 && p.name === 'class')
        const classes = css?.type === 6 ? css.value?.content.split(/\s+/) : undefined
        if (classes?.includes('fixed') && classes.includes('inset-0')) return
        const childFile = imports.get(node.tag)
        if (childFile && /(?:Settings|Editor|Customizer|Manager|ProviderList)$/.test(node.tag)) {
          read(childFile, scope)
        }
        if (classes?.includes('card')) scope = { ...parent, tab: scope.tab }
        const anchor = node.props.find(p => p.type === 6 && p.name === 'id')
        const section = anchor?.type === 6 && anchor.value?.content.match(/^settings-section-(.+)$/)?.[1]
        if (section) scope.section = section
        if (/^(label|legend|h2|h3|h4|summary)$/.test(node.tag)) {
          const label = copy(node, prefix)
          if (!label || label === 'admin.settings.emailTabDisabledTitle') return
          const description = hint && copy(hint, prefix)
          if (section || (scope.section && anchor?.type === 6 && anchor.value?.content === scope.section)) {
            fields.push({ ...scope, id: '', label, hint: description })
            return
          }
          const key = typeof label === 'string'
            ? label.replace(/^admin\.settings\./, '')
            : createHash('sha256').update(label[1]).digest('hex').slice(0, 12)
          let id = key
          for (let n = 2; ids.has(id); n++) id = key + '-' + n
          ids.add(id)
          fields.push({ ...scope, id, label, hint: description })
          if (!scope.section && /^(h2|h3|summary)$/.test(node.tag)) scope.section = id
          const pos = node.loc.start.offset + node.tag.length + 1
          code += source.slice(offset, pos) + ' data-settings-field="' + id + '"'
          offset = pos
          return
        }
      }
      const children = node.children.filter((child): child is Element => child.type === 1)
      for (let i = 0; i < children.length; i++) {
        const next = children.slice(i + 1).find(el => el.tag === 'p' || el.tag === 'label' || el.tag === 'legend')
        visit(children[i], scope, next?.tag === 'p' ? next : children.length <= 3 ? hint : undefined)
      }
    }
    for (const node of template.ast.children) visit(node, { ...parent })
    files.set(file, code + source.slice(offset))
  }

  function collect() {
    files.clear()
    fields.length = 0
    ids.clear()
    read(resolve(__dirname, 'src/views/admin/SettingsView.vue'), { tab: '' })
  }

  return {
    name: 'settings-fields',
    enforce: 'pre',
    buildStart: collect,
    resolveId: id => id === moduleId ? '\0' + id : undefined,
    load: id => id === '\0' + moduleId ? 'export default ' + JSON.stringify(fields) : undefined,
    transform: (_, id) => files.has(id) ? { code: files.get(id)!, map: null } : undefined,
    handleHotUpdate(ctx) {
      if (!files.has(ctx.file)) return
      collect()
      const catalogue = ctx.server.moduleGraph.getModuleById('\0' + moduleId)
      if (catalogue) return [...ctx.modules, catalogue]
    }
  }
}
