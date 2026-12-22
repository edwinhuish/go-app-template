/**
 * plugin-cli 的闭环测试：生成模板 → 生成类型 → 打包产物。
 *
 * 三条命令各自都能单独跑通，串起来就是「新建一个插件」的完整路径。
 * 测试在临时目录里做，不碰仓库里的插件源码。
 */
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { test } from "node:test";

/** apps/plugins 目录（本文件在它的 test/ 子目录下）。 */
const appDir = path.resolve(import.meta.dirname, "..");
/** CLI 入口。 */
const cli = path.join(appDir, "bin", "plugin-cli.mjs");
/** 本地 tsc（类型检查这一步的主防线）。 */
const tscBin = path.join(appDir, "node_modules", ".bin", "tsc");

/** 测试用的能力目录：与真实目录同构，但内容很小，断言才写得清楚。 */
const catalog = {
  version: 1,
  capabilities: [
    {
      name: "storage",
      summary: "测试用存储",
      actions: ["read", "write"],
      limits: { max_value_bytes: 1024 },
    },
  ],
  reserved: ["fs"],
};

/** 建一个临时工程目录：带能力目录、tsconfig 与 SDK 运行时。 */
function makeWorkspace() {
  const dir = mkdtempSync(path.join(tmpdir(), "plugin-cli-test-"));
  mkdirSync(path.join(dir, "src"), { recursive: true });
  mkdirSync(path.join(dir, "plugins"), { recursive: true });

  writeFileSync(path.join(dir, "capabilities.json"), JSON.stringify(catalog, null, 2), "utf8");
  writeFileSync(
    path.join(dir, "tsconfig.json"),
    JSON.stringify(
      {
        compilerOptions: {
          target: "ES2020",
          module: "ESNext",
          moduleResolution: "bundler",
          // 与真实工程一致：SDK 走别名引入，不用跨目录的相对路径。
          baseUrl: ".",
          paths: {
            "@sdk": ["src/sdk"],
            "@sdk/*": ["src/*"],
          },
          lib: ["ES2020"],
          strict: true,
          noEmit: true,
          skipLibCheck: true,
          types: [],
        },
        include: ["plugins/**/*.ts", "src/**/*.d.ts"],
      },
      null,
      2,
    ),
    "utf8",
  );
  // SDK 运行时是真实实现，测试拷一份过去：生成的插件要能真的被打包。
  copyFileSync(path.join(appDir, "src", "sdk.js"), path.join(dir, "src", "sdk.js"));
  return dir;
}

/** 跑一次 CLI。 */
function cli_(args, cwd) {
  return execFileSync(process.execPath, [cli, ...args], { cwd, encoding: "utf8" });
}

test("new 生成插件模板", () => {
  const dir = makeWorkspace();

  cli_(["new", "demo"], dir);

  const source = readFileSync(path.join(dir, "plugins", "demo", "index.ts"), "utf8");
  assert.match(source, /definePlugin/);
  assert.match(source, /name: "demo"/);
  assert.match(source, /permissions: \[\]/);
});

test("new 拒绝覆盖已有插件", () => {
  const dir = makeWorkspace();
  cli_(["new", "demo"], dir);

  assert.throws(() => cli_(["new", "demo"], dir), /已存在/);
});

test("types 由能力目录生成插件侧类型", () => {
  const dir = makeWorkspace();

  cli_(["types", "--catalog", path.join(dir, "capabilities.json")], dir);

  const dts = readFileSync(path.join(dir, "src", "sdk.d.ts"), "utf8");
  assert.match(dts, /'storage\.read'/);
  assert.match(dts, /'storage\.write'/);
  assert.match(dts, /export declare function definePlugin/);
  assert.match(dts, /storage: StorageCapability/);
});

test("build 打出带 __manifest 的单文件产物", () => {
  const dir = makeWorkspace();
  cli_(["new", "demo"], dir);
  cli_(["types", "--catalog", path.join(dir, "capabilities.json")], dir);

  cli_(["build", "demo", "--out-dir", path.join(dir, "dist")], dir);

  const artifact = readFileSync(path.join(dir, "dist", "demo.js"), "utf8");
  assert.match(artifact, /__manifest/);
  assert.match(artifact, /__handle/);
  assert.match(artifact, /name: "demo"/);
});

test("build 拒绝清单与目录名不一致的插件", () => {
  const dir = makeWorkspace();
  cli_(["new", "demo"], dir);
  cli_(["types", "--catalog", path.join(dir, "capabilities.json")], dir);

  // 把源码里的插件名改成别的：产物与目录对不上，宿主会寻址到错的插件。
  const entry = path.join(dir, "plugins", "demo", "index.ts");
  writeFileSync(
    entry,
    readFileSync(entry, "utf8").replace('name: "demo"', 'name: "other"'),
    "utf8",
  );

  assert.throws(() => cli_(["build", "demo", "--out-dir", path.join(dir, "dist")], dir), /不一致/);
});

test("未登记的权限路径在类型检查阶段就报错", () => {
  const dir = makeWorkspace();
  cli_(["new", "demo"], dir);
  cli_(["types", "--catalog", path.join(dir, "capabilities.json")], dir);

  const entry = path.join(dir, "plugins", "demo", "index.ts");
  writeFileSync(
    entry,
    readFileSync(entry, "utf8").replace("permissions: []", 'permissions: ["storage.readd"]'),
    "utf8",
  );

  assert.throws(
    () =>
      execFileSync(tscBin, ["--noEmit", "-p", dir], { cwd: dir, encoding: "utf8", stdio: "pipe" }),
    (err) => {
      const output = `${err.stdout ?? ""}${err.stderr ?? ""}`;
      assert.match(output, /storage\.readd/);
      return true;
    },
  );
});
