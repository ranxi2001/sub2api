import { createRequire } from 'node:module'
import { resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = fileURLToPath(new URL('../../frontend/', import.meta.url))
const target = resolve(process.argv[2])
const require = createRequire(import.meta.url)
const vite = require.resolve('vite', { paths: [target, root] })
const esbuild = createRequire(vite)('esbuild')
esbuild.buildSync({
  entryPoints: [resolve(root, 'src/api/webChatSync.ts')],
  outfile: resolve(target, 'src/lib/sub2Sync.js'),
  bundle: true, platform: 'browser', format: 'esm', target: 'es2022',
  define: { 'import.meta.env.VITE_API_BASE_URL': '"/api/v1"' },
  nodePaths: [resolve(target, 'node_modules')]
})
