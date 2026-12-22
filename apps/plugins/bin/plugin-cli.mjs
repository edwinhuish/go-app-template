#!/usr/bin/env node
/**
 * plugin-cli：插件子项目的命令行工具。
 *
 * 只做三件事，多一件都不做：
 *
 *   1. new <名字>     按模板生成一个插件目录与入口文件
 *   2. types          由能力目录生成插件侧类型（src/sdk.d.ts）
 *   3. build [名字]   用 esbuild 把插件打成单文件 JS 产物
 *
 * 工具本身不依赖任何运行时框架，只用 Node 内置模块 + esbuild，
 * 因此「装依赖 → 打包」这条链路在 CI 与本地完全一致。
 *
 * 产物约定（宿主与产物之间的接口，不要随手改）：
 *   - 产物是一个 IIFE 脚本，执行后必须把 globalThis.__manifest 暴露出来，
 *     宿主据此读插件名、版本与声明的能力；
 *   - 产物还必须暴露 globalThis.__handle，宿主用它执行一次请求。
 */
import { existsSync } from "node:fs";
import { mkdir, readFile, readdir, writeFile } from "node:fs/promises";
import path from "node:path";
import process from "node:process";
import vm from "node:vm";

import * as esbuild from "esbuild";

/** 默认的插件源码目录（相对当前工作目录）。 */
const DEFAULT_PLUGINS_DIR = "plugins";
/** 默认的产物输出目录（相对当前工作目录）。 */
const DEFAULT_OUT_DIR = "dist";
/** 默认的能力目录文件（相对当前工作目录）。 */
const DEFAULT_CATALOG_FILE = "capabilities.json";
/** 生成的插件侧类型声明的位置（相对当前工作目录）。 */
const DEFAULT_TYPES_FILE = "src/sdk.d.ts";

/**
 * 各动作的签名约定。
 *
 * 生成器只认这张表：表里没有的动作给通用签名（`(...args: unknown[]) => unknown`），
 * 而不是猜一个可能错的签名——猜错的类型比没有类型更危险。
 */
const ACTION_SIGNATURES = {
  read: { params: ["key: string"], returns: "string | null" },
  write: { params: ["key: string", "value: string"], returns: "void" },
};

/** 打印用法。 */
function usage() {
  process.stdout.write(
    [
      "用法：",
      "  plugin-cli new <名字>                     生成插件模板",
      "  plugin-cli types [--catalog <文件>]       由能力目录生成插件侧类型",
      "  plugin-cli build [名字] [--watch]         打包插件到 dist/",
      "",
      "选项：",
      "  --catalog <文件>   能力目录（默认 ./" + DEFAULT_CATALOG_FILE + "）",
      "  --out <文件>       类型输出位置（默认 ./" + DEFAULT_TYPES_FILE + "）",
      "  --out-dir <目录>   产物输出目录（默认 ./" + DEFAULT_OUT_DIR + "）",
      "  --plugins-dir <目录> 插件源码目录（默认 ./" + DEFAULT_PLUGINS_DIR + "）",
      "",
    ].join("\n"),
  );
}

/** 解析命令行参数：位置参数 + --key=value / --key value 形式的开关。 */
function parseArgs(argv) {
  const positional = [];
  const flags = {};
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    if (!arg.startsWith("--")) {
      positional.push(arg);
      continue;
    }
    const body = arg.slice(2);
    const eq = body.indexOf("=");
    if (eq >= 0) {
      flags[body.slice(0, eq)] = body.slice(eq + 1);
      continue;
    }
    const next = argv[i + 1];
    if (next !== undefined && !next.startsWith("--")) {
      flags[body] = next;
      i++;
    } else {
      flags[body] = true;
    }
  }
  return { positional, flags };
}

/** 插件模板：生成的入口文件长这样。 */
function pluginTemplate(name) {
  return `import { definePlugin } from "@sdk";

export default definePlugin({
  name: "${name}",
  version: "0.1.0",
  // 声明这个插件要用到的能力路径。路径必须已在能力目录里登记过，
  // 写错未登记的路径会在类型检查阶段直接报错。
  permissions: [],
  setup(ctx) {
    return {
      status: 200,
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        plugin: "${name}",
        method: ctx.request.method,
        path: ctx.request.path,
        user: ctx.identity.user_name,
      }),
    };
  },
});
`;
}

/** new <名字>：生成插件目录与入口文件。 */
async function cmdNew(positional) {
  const name = positional[0];
  if (!name) {
    throw new Error("用法：plugin-cli new <名字>");
  }
  if (!/^[a-z][a-z0-9_-]*$/.test(name)) {
    throw new Error(`插件名 ${name} 不合法：只允许小写字母开头的小写字母、数字、下划线与连字符`);
  }

  const dir = path.join(DEFAULT_PLUGINS_DIR, name);
  if (existsSync(dir)) {
    throw new Error(`${dir} 已存在，不覆盖已有插件`);
  }

  await mkdir(dir, { recursive: true });
  await writeFile(path.join(dir, "index.ts"), pluginTemplate(name), "utf8");
  process.stdout.write(`已生成插件模板：${dir}/index.ts\n`);
}

/**
 * 读取能力目录。
 *
 * 能力目录是「已登记能力」的唯一事实来源：宿主按它判权，
 * 插件侧的类型也由它生成——两边共用一份，就不会漂移。
 */
async function readCatalog(file) {
  let raw;
  try {
    raw = await readFile(file, "utf8");
  } catch {
    throw new Error(
      `读不到能力目录 ${file}。它由宿主侧维护，` +
        `请用仓库根目录的 task types:sync 生成插件侧类型。`,
    );
  }
  let parsed;
  try {
    parsed = JSON.parse(raw);
  } catch (err) {
    throw new Error(`能力目录 ${file} 不是合法 JSON：${err.message}`);
  }
  if (!parsed || !Array.isArray(parsed.capabilities)) {
    throw new Error(`能力目录 ${file} 缺少 capabilities 数组`);
  }
  return parsed;
}

/** 收集能力目录里的全部路径与能力定义。 */
function collectCapabilities(catalog) {
  const paths = [];
  const byName = new Map();
  for (const cap of catalog.capabilities) {
    const actions = Array.isArray(cap.actions) ? cap.actions : [];
    byName.set(cap.name, { cap, actions });
    for (const action of actions) {
      paths.push(`${cap.name}.${action}`);
    }
  }
  paths.sort();
  return { paths, byName };
}

/**
 * 生成插件侧类型声明。
 *
 * 关键点：能力路径被写成**字面量联合类型**，所以插件声明
 * `permissions: ["storage.read"]` 时，写错一个字符（`storage.readd`）
 * 会在类型检查阶段就报错，而不是等到运行时被宿主拒绝。
 */
function renderTypes(catalog) {
  const { paths, byName } = collectCapabilities(catalog);
  const lines = [];

  lines.push("// 本文件由 `plugin-cli types` 生成，请勿手改。");
  lines.push("// 重新生成：仓库根目录 `task types:sync`。");
  lines.push("// 源：能力目录（capabilities.json）——能力路径以它为准。");
  lines.push("");
  lines.push("/** 已登记的能力路径。写错路径会在类型检查阶段直接报错。 */");
  lines.push(
    paths.length > 0
      ? `export type Permission = ${paths.map((p) => `'${p}'`).join(" | ")};`
      : "export type Permission = never;",
  );
  lines.push("");
  lines.push("/** 插件收到的请求。 */");
  lines.push("export interface PluginRequest {");
  lines.push("  method: string;");
  lines.push("  path: string;");
  lines.push("  query: Record<string, string>;");
  lines.push("  headers: Record<string, string>;");
  lines.push("  body: string;");
  lines.push("}");
  lines.push("");
  lines.push("/** 宿主注入的可信身份（客户端自带的同名头已被剥掉）。 */");
  lines.push("export interface PluginIdentity {");
  lines.push("  user_id: string;");
  lines.push("  user_name: string;");
  lines.push("  role: string;");
  lines.push("  team_id: string;");
  lines.push("}");
  lines.push("");
  lines.push("/** 插件给出的响应。body 是字符串时原样输出，否则按 JSON 编码。 */");
  lines.push("export interface PluginResponse {");
  lines.push("  status?: number;");
  lines.push("  headers?: Record<string, string>;");
  lines.push("  body?: string | object | unknown[];");
  lines.push("}");
  lines.push("");

  // 每个能力一个接口，方法由该能力登记的动作生成。
  for (const [name, { cap, actions }] of byName) {
    const limit = cap?.limits?.max_value_bytes;
    const suffix = limit ? `（单值上限 ${limit} 字节）` : "";
    lines.push(`/** ${cap?.summary || name} 能力${suffix}。 */`);
    lines.push(`export interface ${capitalize(name)}Capability {`);
    for (const action of actions) {
      const sig = ACTION_SIGNATURES[action];
      if (sig) {
        lines.push(`  ${action}(${sig.params.join(", ")}): ${sig.returns};`);
      } else {
        lines.push(`  ${action}(...args: unknown[]): unknown;`);
      }
    }
    lines.push("}");
    lines.push("");
  }

  lines.push("/** 插件上下文。 */");
  lines.push("export interface PluginContext {");
  lines.push("  request: PluginRequest;");
  lines.push("  identity: PluginIdentity;");
  lines.push("  /** 这个插件实际拿到的能力路径。 */");
  lines.push("  granted: readonly Permission[];");
  for (const name of byName.keys()) {
    lines.push(`  ${name}: ${capitalize(name)}Capability;`);
  }
  lines.push("}");
  lines.push("");
  lines.push("/** 插件定义。permissions 只能取已登记的能力路径。 */");
  lines.push("export interface PluginDefinition {");
  lines.push("  name: string;");
  lines.push("  version: string;");
  lines.push("  permissions: readonly Permission[];");
  lines.push("  setup(ctx: PluginContext): PluginResponse;");
  lines.push("}");
  lines.push("");
  lines.push("/** definePlugin 的签名。 */");
  lines.push("export type DefinePlugin = (def: PluginDefinition) => PluginDefinition;");
  lines.push("");
  lines.push("export declare function definePlugin(def: PluginDefinition): PluginDefinition;");
  lines.push("");

  return lines.join("\n");
}

/** 首字母大写，用于类型名。 */
function capitalize(text) {
  return text.charAt(0).toUpperCase() + text.slice(1);
}

/** types：由能力目录生成插件侧类型。 */
async function cmdTypes(flags) {
  const catalogFile = path.resolve(String(flags.catalog ?? DEFAULT_CATALOG_FILE));
  const outFile = path.resolve(String(flags.out ?? DEFAULT_TYPES_FILE));

  const catalog = await readCatalog(catalogFile);
  await mkdir(path.dirname(outFile), { recursive: true });
  await writeFile(outFile, renderTypes(catalog), "utf8");

  const { paths } = collectCapabilities(catalog);
  process.stdout.write(
    `已生成插件类型 ${path.relative(process.cwd(), outFile)}` +
      `（能力路径 ${paths.length} 条：${paths.join(", ") || "无"}）\n`,
  );
}

/** 列出插件源码目录下的插件（以含 index.ts 的子目录为准）。 */
async function listPlugins(pluginsDir) {
  let entries;
  try {
    entries = await readdir(pluginsDir, { withFileTypes: true });
  } catch {
    return [];
  }
  const names = [];
  for (const entry of entries) {
    if (!entry.isDirectory()) continue;
    if (!existsSync(path.join(pluginsDir, entry.name, "index.ts"))) continue;
    names.push(entry.name);
  }
  names.sort();
  return names;
}

/**
 * 产物尾注：把插件定义翻译成宿主要的形状。
 *
 * 宿主读 globalThis.__manifest 拿清单，用 globalThis.__handle 执行请求。
 * 尾注在打包时拼在产物末尾，因此能直接引用打包产物里的 __plugin 变量。
 */
const FOOTER = `;(function () {
  var ns = typeof __plugin !== "undefined" ? __plugin : null;
  var def = ns && ns.default ? ns.default : ns;
  if (!def || typeof def.setup !== "function") {
    throw new Error("插件没有导出 definePlugin({...}) 的结果");
  }
  var permissions = def.permissions || [];
  globalThis.__manifest = {
    name: def.name,
    version: def.version || "0.0.0",
    permissions: permissions
  };
  globalThis.__handle = function (ctx) {
    var sdk = def.__sdk;
    var c = sdk && sdk.createContext ? sdk.createContext(ctx, permissions) : ctx;
    return def.setup(c);
  };
})();
`;

/** 打包一个插件，返回产物文本。 */
async function bundlePlugin(name, pluginsDir) {
  const entry = path.join(pluginsDir, name, "index.ts");
  const result = await esbuild.build({
    entryPoints: [entry],
    bundle: true,
    write: false,
    format: "iife",
    globalName: "__plugin",
    platform: "browser",
    target: "es2020",
    legalComments: "none",
    logLevel: "silent",
  });
  return result.outputFiles[0].text;
}

/**
 * 从产物里读出插件清单。
 *
 * 在 Node 的 vm 沙箱里跑一遍产物：既是「产物确实能跑」的验证，
 * 也是拿到 name / version / permissions 的唯一途径——它们本来就在插件源码里，
 * 不另存一份（两份必然漂移）。
 */
function readManifest(code, name) {
  const sandbox = vm.createContext({});
  try {
    vm.runInContext(code, sandbox, { filename: `${name}.js` });
  } catch (err) {
    throw new Error(`执行产物 ${name}.js 失败：${err.message}`);
  }
  const ns = sandbox.__plugin;
  const def = ns && ns.default ? ns.default : ns;
  if (!def || typeof def.setup !== "function") {
    throw new Error(`产物 ${name}.js 没有导出 definePlugin({...}) 的结果`);
  }
  if (def.name !== name) {
    throw new Error(
      `产物清单里的插件名是 ${def.name}，与目录名 ${name} 不一致` +
        `（宿主按文件名寻址，名字不一致会让请求打错插件）`,
    );
  }
  return {
    name: def.name,
    version: def.version || "0.0.0",
    permissions: Array.isArray(def.permissions) ? def.permissions : [],
  };
}

/** build [名字]：打包插件到产物目录。 */
async function cmdBuild(positional, flags) {
  const pluginsDir = path.resolve(String(flags["plugins-dir"] ?? DEFAULT_PLUGINS_DIR));
  const outDir = path.resolve(String(flags["out-dir"] ?? DEFAULT_OUT_DIR));
  const only = positional[0];

  const names = await listPlugins(pluginsDir);
  if (names.length === 0) {
    process.stdout.write(`${path.relative(process.cwd(), pluginsDir)} 下没有插件，跳过\n`);
    return;
  }
  const targets = only ? names.filter((n) => n === only) : names;
  if (targets.length === 0) {
    throw new Error(`没有名为 ${only} 的插件（可选：${names.join(", ")}）`);
  }

  await mkdir(outDir, { recursive: true });

  for (const name of targets) {
    const code = await bundlePlugin(name, pluginsDir);
    const manifest = readManifest(code, name);
    const outFile = path.join(outDir, `${name}.js`);
    await writeFile(outFile, `${code}\n${FOOTER}`, "utf8");
    process.stdout.write(
      `已打包 ${name} v${manifest.version} → ${path.relative(process.cwd(), outFile)}` +
        `（能力：${manifest.permissions.join(", ") || "无"}）\n`,
    );
  }
}

/** build --watch：监听源码变化并重新打包。 */
async function cmdBuildWatch(positional, flags) {
  const pluginsDir = path.resolve(String(flags["plugins-dir"] ?? DEFAULT_PLUGINS_DIR));
  const outDir = path.resolve(String(flags["out-dir"] ?? DEFAULT_OUT_DIR));
  const only = positional[0];

  const names = await listPlugins(pluginsDir);
  if (names.length === 0) {
    process.stdout.write(`${path.relative(process.cwd(), pluginsDir)} 下没有插件，监听中…\n`);
  }

  await mkdir(outDir, { recursive: true });

  const buildOptions = {
    bundle: true,
    write: false,
    format: "iife",
    globalName: "__plugin",
    platform: "browser",
    target: "es2020",
    legalComments: "none",
    logLevel: "silent",
  };

  const rebuild = async (name) => {
    const result = await esbuild.build({
      ...buildOptions,
      entryPoints: [path.join(pluginsDir, name, "index.ts")],
    });
    const code = result.outputFiles[0].text;
    const manifest = readManifest(code, name);
    await writeFile(path.join(outDir, `${name}.js`), `${code}\n${FOOTER}`, "utf8");
    process.stdout.write(
      `已打包 ${name} v${manifest.version} → ${path.relative(process.cwd(), outDir)}/${name}.js\n`,
    );
  };

  for (const name of names) {
    if (only && name !== only) continue;
    await rebuild(name);
  }

  const ctx = await esbuild.context({
    ...buildOptions,
    entryPoints: names
      .filter((n) => !only || n === only)
      .map((n) => path.join(pluginsDir, n, "index.ts")),
    plugins: [
      {
        name: "rebuild",
        setup(build) {
          build.onEnd(async (result) => {
            if (result.errors.length > 0) {
              process.stderr.write(`打包失败：${result.errors.map((e) => e.text).join("; ")}\n`);
              return;
            }
            for (const name of names) {
              if (only && name !== only) continue;
              try {
                await rebuild(name);
              } catch (err) {
                process.stderr.write(`${err.message}\n`);
              }
            }
          });
        },
      },
    ],
  });
  await ctx.watch();
  process.stdout.write("监听插件源码变化中（Ctrl-C 退出）…\n");
}

/** 主入口。 */
async function main() {
  const [command, ...rest] = process.argv.slice(2);
  const { positional, flags } = parseArgs(rest);

  switch (command) {
    case "new":
      await cmdNew(positional);
      return;
    case "types":
      await cmdTypes(flags);
      return;
    case "build":
      if (flags.watch) {
        await cmdBuildWatch(positional, flags);
        return;
      }
      await cmdBuild(positional, flags);
      return;
    case "help":
    case "--help":
    case "-h":
      usage();
      return;
    default:
      usage();
      process.exitCode = 1;
  }
}

main().catch((err) => {
  process.stderr.write(`✗ ${err.message}\n`);
  process.exitCode = 1;
});
