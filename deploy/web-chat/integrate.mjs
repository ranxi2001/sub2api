// Apply only inside the deployment owner's clean, isolated Open WebUI checkout.
import { execFileSync } from 'node:child_process'
import { realpathSync } from 'node:fs'
import { fileURLToPath } from 'node:url'

if (!process.argv[2]) throw new Error('请提供独立的 Open WebUI 源码目录')
const cwd = realpathSync(process.argv[2])
const git = (...args) => execFileSync('git', args, { cwd, encoding: 'utf8' }).trim()
const revision = '926f826eaef6179c092a936eede6c7363e425975'
if (realpathSync(git('rev-parse', '--show-toplevel')) !== cwd || git('rev-parse', 'HEAD') !== revision) {
  throw new Error('需要 Open WebUI v0.13.5 的独立工作树根目录')
}
if (git('status', '--porcelain', '--', 'src', 'svelte.config.js', 'backend/open_webui')) {
  throw new Error('目标源码存在改动，请使用干净工作树')
}
const patch = fileURLToPath(new URL('open-webui-0.13.5.patch', import.meta.url))
git('apply', '--check', '--unidiff-zero', patch)
git('apply', '--unidiff-zero', patch)
console.log('已应用 /chat/ 前后端适配。图片默认关闭，启用时请同步安装补丁后的 Python 后端并按 docs/web-chat.md 配置两端。')
