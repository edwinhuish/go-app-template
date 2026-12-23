# apps/plugins — 插件子项目开发规范

本文件是**插件子项目规范的唯一正本**，只管 `apps/plugins/` 下的改动。目标不是描述项目，
而是约束改动：照着做，改出来的插件和现有的看起来像一个人写的。

**本文件自包含**：只描述本目录的约定、结构与用法，不引用任何目录之外的文档——仓库根的说明、
公共契约、`apps/` 下其他子项目的规范都不在这里出现。需要跨项目的信息（宿主协议、能力目录）
下面直接给出，读这一份就能开工。

## 0. 独立工程约束

- **改代码必须同改本文件。** 本文件写的是「现在长什么样」，不是历史。改到插件协议、
  目录结构、任务名、CLI 用法时，在同一个提交里更新对应段落。
- 本地工具链要求 **Node ≥ 20**、**pnpm ≥ 11**（`package.json` 的 `engines`），
  包管理器锁死 `pnpm@12.10.1`（`packageManager` 字段）。用别的包管理器装依赖会得到不同的锁文件。
- 不 import 仓库根或 `apps/` 下其他子项目的代码，也不读它们的文件当配置；
  插件与宿主只通过**能力目录**和 **`/x/<插件名>/...`** 这条 HTTP 路径见面。
- 不依赖本目录之外的任何文件才能构建：`task install && task build` 单独跑必须成功。
- 外部编排方（仓库根的统一入口）按**任务名**调用本目录的 `Taskfile.yml`，所以这些名字要保持：
  `install`（可带 `-- --ci`）/ `dev` / `build` / `lint` / `fmt` / `test` / `clean` / `types` / `new`。
  单端入口是 `task plugins:<任务>`，全量入口派发这几个名字，没定义就跳过本端。
- 根目录有两种调法，都把参数**原样**转进来：`task plugins:<任务> -- <参数...>`（根 Taskfile 的
  `includes` 直连本目录，参数零解析）、以及全局命令的 `task -d apps/plugins <任务> -- <参数...>`。
  其中可能有属于其他子项目的开关，因此本端的任务只挑自己认识的参数用，
  对不认识的参数**一律忽略、不报错**（`install` 只认 `--ci`）。
- `package.json` 的 `version` 字段保留原样，不要删。

## 1. 目录约定

```
apps/plugins/
├── bin/plugin-cli.mjs      插件 CLI（new / types / build），用 node 直接跑，不依赖构建步骤
├── src/
│   ├── sdk.js              运行时：definePlugin、能力上下文、宿主回调
│   └── sdk.d.ts            生成物：由能力目录生成，不要手写
├── plugins/<名字>/index.ts 每个插件一个目录，入口固定叫 index.ts
├── dist/                   产物目录（构建输出，不入库）
└── test/                   node --test 用例
```

- 插件目录名 = 插件名 = 产物文件名（`plugins/hello` → `dist/hello.js`）。
  宿主按文件名寻址，名字对不上会打到别的插件。
- `src/sdk.d.ts` 是**生成物**：改它会在下次 `task types:sync` 时被覆盖。
  要改类型定义，改能力目录，再重新生成。
- `dist/` 不入库（`.gitignore` 已排除），产物随构建产生。

## 2. plugin-cli

CLI 是一个单文件脚本（`bin/plugin-cli.mjs`），只做三件事：

| 命令 | 作用 |
|---|---|
| `plugin-cli new <名字>` | 按模板生成 `plugins/<名字>/index.ts` 与入口文件，导出 `definePlugin({...})` |
| `plugin-cli types` | 读能力目录，生成 `src/sdk.d.ts` |
| `plugin-cli build [名字]` | 用 esbuild 把单个或全部插件打成单文件 JS，输出到 `dist/`；`--watch` 进入监听模式 |

等价的任务入口：`task plugins:new -- <名字>`、`task plugins:types`、`task plugins:build`。

细节：

- `build` 的产物是 IIFE，尾部会挂上 `globalThis.__manifest`（`name` / `version` / `permissions`）
  与 `globalThis.__handle`。宿主靠这两个全局变量装载插件。
- `build` 会用 `node:vm` 读回产物里的清单，**校验 `name` 与目录名一致**，不一致直接失败——
  这类错在装载期才发现，排查起来很费时间。
- `types` 需要能力目录的路径。根目录的 `task types:sync` 会把路径传进来；
  单独跑时用 `--catalog <路径>` 指定。
- `types` 生成的声明里，能力路径是**字面量联合类型**（`'storage.read' | 'storage.write'`）。
  写错未登记的权限路径，`tsc --noEmit` 就会报错——这是「声明即接口」在类型层的落点。

## 3. 写一个插件

最小示例（完整版见 `plugins/hello/index.ts`）：

```ts
import { definePlugin } from '@sdk';

export default definePlugin({
  name: 'hello',
  version: '0.1.0',
  permissions: ['storage.read'],
  setup(ctx) {
    return {
      status: 200,
      headers: { 'content-type': 'application/json' },
      body: { hello: ctx.identity.user_name, path: ctx.request.path },
    };
  },
});
```

约定：

- `definePlugin` 是唯一入口，返回值要能过 `src/sdk.d.ts` 的类型检查。
- SDK 用别名 `@sdk` 引入（`tsconfig.json` 的 `paths` 里定义，指向 `src/sdk`）。
  不用 `../../src/sdk` 这类相对路径：跨目录的相对路径会让「本目录能独立构建」的检查误判。
- `permissions` 写**能力目录里登记过的路径**，逐字相同，不支持通配符。
- `setup(ctx)` 直接返回响应。`ctx` 上有 `request`（方法 / 路径 / 查询串 / 头 / 请求体）、
  `identity`（`user_id` / `user_name` / `role` / `team_id`）、`granted`（实际授权的能力路径），
  以及按能力划分的命名空间（如 `ctx.storage.read(key)`）。
- 能力命名空间是**动态**的：宿主按授权决定给不给。类型上由生成的声明兜住，
  但运行期宿主还会再判一次（调用期二次判权）。
- 插件 API 是**同步**的：宿主调用 `handler` 时不等待 Promise。别在插件里发起异步 I/O——
  插件能用的能力都是宿主提供的进程内调用。

## 4. 能力与权限

能力目录是宿主与插件之间的**唯一事实来源**：宿主按它判权，插件侧的类型由它生成。
当前目录登记的能力（模板只保留最小演示能力，不预置业务能力）：

| 能力 | 动作 | 限制 |
|---|---|---|
| `storage` | `storage.read` / `storage.write` | 单值 ≤ 64KB，按插件隔离（插件之间看不到彼此的键） |

保留字 `fs` / `exec` / `websocket` **没有登记任何动作**，调用一律失败。
它们是「将来也许会开」的名字，现在不能写进 `permissions`。

给插件加新能力，要改能力目录并重新生成类型，不是改插件源码里的类型断言。

## 5. 响应

插件返回 `{ status?, headers?, body? }`（`body` 是字符串时原样输出，是对象时按 JSON 编码），
或者直接返回一个 JSON 值（视作 200）。

宿主的硬限制（常量，不是配置项）：

| 项 | 限制 |
|---|---|
| 响应体 | ≤ 1MB，越界按运行故障处理 |
| `Set-Cookie` | 一律丢弃（插件不是浏览器，不该借响应种会话 Cookie） |
| 单次请求 | 3 秒；死循环会被引擎的中断回调抢占 |
| 身份头 | 客户端自带的 `X-User-Id` / `X-User-Name` / `X-User-Role` / `X-Team-Id` 在进插件前就被剥掉 |

## 6. 运行与自检

在本目录执行（不必依赖仓库根的入口）：

```bash
task install             # pnpm install
task install -- --ci     # pnpm install --frozen-lockfile（锁文件与 package.json 不一致直接失败）
task dev                 # 监听插件源码变化并重新打包到 dist/
task build               # 打包全部插件到 dist/
task types -- --catalog <能力目录路径>   # 生成 src/sdk.d.ts
task new -- <名字>       # 生成插件模板
task lint                # tsc --noEmit
task fmt                 # prettier --write .
task test                # node --test
task clean               # 删 dist/
```

pnpm 的运行时锁目录指到本目录的 `.cache/runtime`（`XDG_RUNTIME_DIR`）：pnpm 给「包管理器
引擎 store」加锁时，锁目录放在 `$XDG_RUNTIME_DIR`（桌面环境默认 `/run/user/<uid>`），
那是工作区之外的目录——AI 编码环境（DSH 之类）的文件沙箱里只读，pnpm 会直接失败
（`Failed to open the store operation lock ... Read-only file system`）。
`.cache/` 不入库，删掉不影响构建。要换位置：`task plugins:lint RUNTIME_DIR=/path/to/dir`。
锁目录在**运行时目录**里、不在 store 里，所以部署侧授权了引擎 store 也解决不了它——
这个重定向要留着。

pnpm 的**引擎 store**（`~/.local/share/pnpm/package-manager-store`，物化 `packageManager`
指定版本的 pnpm 本体）留在默认位置，由部署侧在文件沙箱里一次性授权可写：
它也是工作区之外的目录，沙箱里写不了会得到同样的 "read-only file system"，
而它会被执行（pnpm 本体），所以授权等级与 go 的编译缓存同级。

pnpm 的**依赖 store**（`~/.local/share/pnpm/store/v11`）不授权：那里放的是依赖源码，
可写等于允许改写依赖。代价是沙箱里 pnpm 无法从它硬链接到本工程，会退到仓库根的
`.pnpm-store/`（已 gitignore），即每个工程各存一份依赖。

改动后的连带检查：

- 动了插件协议（挂载路径 / 响应形状 / 错误码）→ 同步宿主侧的实现与协议正本；
- 动了能力目录 → 重新生成 `src/sdk.d.ts`（`task types:sync`），并确认 `task lint` 通过；
- 动了 `Taskfile.yml` 的任务名或 `package.json` 的 `scripts` → 确认第 0 节的要求还成立。

## 7. 不要做的事

- 不要手写 `src/sdk.d.ts`：它是生成物，下次同步就被覆盖。
- 不要在插件里写 `fs` / `exec` / `websocket` 的调用：目录里没有登记它们，一律会被拒。
- 不要在插件里发起异步 I/O 或等待 Promise：宿主按同步调用处理。
- 不要在插件里信任客户端带来的身份头：宿主剥掉后再注入可信身份。
- 不要 import 仓库根或其他子项目的代码，也不要读它们的文件当配置（对外只走 HTTP 与能力目录）。
- 不要让本目录的构建依赖目录之外的某个文件或变量：单独拷出去必须还能 `task install && task build`。
- 不要预置业务插件：这个目录是模板，示例只留 `hello` 一个。
