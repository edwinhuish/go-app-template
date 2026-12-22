/**
 * 由后端的 OpenAPI 文档生成前端类型（src/api/schema.d.ts）。
 *
 * 输入是本目录的 openapi.json —— 后端契约在本目录的副本，由根目录的
 * `task types:sync` 用后端导出的文档刷新；输出是前端直接使用的类型。
 *
 * 类型全部来自后端契约：接口路径、参数与响应体形状不再手写，
 * 所以「后端改了接口、前端类型没跟上」这件事在生成这一步就会暴露。
 *
 * 用法：
 *   node scripts/generate-schema.mjs [--spec <openapi.json>]
 */
import { execFileSync } from 'node:child_process'
import { existsSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const appDir = path.resolve(import.meta.dirname, '..')
const outFile = path.join(appDir, 'src', 'api', 'schema.d.ts')

/** 解析 --spec：不给就用本目录的 openapi.json。 */
function parseSpecArg(argv) {
  const idx = argv.indexOf('--spec')
  if (idx >= 0 && argv[idx + 1]) {
    return path.resolve(appDir, argv[idx + 1])
  }
  return path.join(appDir, 'openapi.json')
}

const specPath = parseSpecArg(process.argv.slice(2))

if (!existsSync(specPath)) {
  console.error(`✗ 找不到 OpenAPI 文档：${specPath}`)
  console.error('  先在仓库根目录跑 `task types:sync`（它会用后端导出的文档刷新它）。')
  process.exit(1)
}

const generator = path.join(appDir, 'node_modules', '.bin', 'openapi-typescript')

console.log(`生成前端类型：${path.relative(appDir, specPath)} → src/api/schema.d.ts`)
execFileSync(generator, [specPath, '--output', outFile, '--alphabetize'], {
  cwd: appDir,
  stdio: 'inherit',
})
