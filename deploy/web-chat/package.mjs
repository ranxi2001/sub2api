import { copyFileSync, cpSync, existsSync, mkdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'

const [source, output] = process.argv.slice(2)
if (!source || !output || existsSync(output)) throw new Error('需要源码目录和未使用的输出目录')
const build = join(source, 'build')
if (!readFileSync(join(build, 'index.html'), 'utf8').includes('/chat/_app/')) {
  throw new Error('工作台静态入口缺少 /chat 前缀')
}
mkdirSync(output, { recursive: true })
cpSync(build, output, {
  recursive: true,
  filter: path => !path.endsWith('.map') && path !== join(build, 'pyodide')
})
for (const name of ['LICENSE', 'LICENSE_NOTICE', 'LICENSE_HISTORY']) {
  copyFileSync(join(source, name), join(output, name + '.txt'))
}
// The live workbench text and composer overrides are served separately by Open WebUI.
copyFileSync(fileURLToPath(new URL('custom.css', import.meta.url)), join(output, 'static', 'custom.css'))
