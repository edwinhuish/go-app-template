/**
 * 插件 SDK 的运行时实现。
 *
 * 类型声明在同目录的 `sdk.d.ts`（由 `plugin-cli types` 从能力目录生成）——
 * 能力路径、上下文形状、definePlugin 的签名都来自那份生成物，本文件只管运行时行为。
 *
 * 能力调用的约定：插件侧调用 `ctx.storage.read("k")`，SDK 把它翻译成对宿主回调
 * `__cap(path, payload)` 的一次调用，payload 是 `{"args": [...]}`（位置参数）。
 * 宿主按同一份能力目录解释这些参数，路径逐字精确匹配，不支持通配符。
 */

const CAP_HOST_FUNC = "__cap";

/**
 * 声明一个插件。
 *
 * 只做校验与挂载，不改变定义本身：宿主读的是导出的默认值，
 * 这里保证 name / permissions 这两个字段存在，避免运行期才发现插件没声明能力。
 */
export function definePlugin(def) {
  if (!def || typeof def !== "object") {
    throw new TypeError("definePlugin 需要一个定义对象");
  }
  if (typeof def.name !== "string" || def.name === "") {
    throw new TypeError("插件定义缺少 name");
  }
  if (!Array.isArray(def.permissions)) {
    throw new TypeError(`插件 ${def.name} 的 permissions 必须是数组`);
  }
  return { ...def, __sdk: { createContext } };
}

/**
 * 构造交给插件的上下文。
 *
 * 上下文用 Proxy 兜住未知属性：属性名当作能力命名空间，
 * 于是 `ctx.storage.read(...)` 成立，而具体存了哪些能力由宿主的授权决定，
 * SDK 不需要知道能力目录长什么样。
 */
function createContext(ctx, permissions) {
  const base = {
    request: ctx?.request ?? { method: "", path: "/", query: {}, headers: {}, body: "" },
    identity: ctx?.identity ?? { user_id: "", user_name: "", role: "", team_id: "" },
    granted: Array.isArray(ctx?.granted) ? ctx.granted : permissions,
  };

  const granted = new Set(base.granted);
  return new Proxy(base, {
    get(target, prop) {
      if (prop in target) {
        return target[prop];
      }
      return new Proxy(
        {},
        {
          get(_target, action) {
            return (...args) => callCapability(`${String(prop)}.${String(action)}`, args, granted);
          },
        },
      );
    },
  });
}

/** 调一次宿主能力。宿主返回一段 JSON 字符串。 */
function callCapability(path, args, granted) {
  if (!granted.has(path)) {
    throw new Error(`未授权的能力：${path}`);
  }
  const hostFn = globalThis[CAP_HOST_FUNC];
  if (typeof hostFn !== "function") {
    throw new Error("宿主没有提供能力回调，插件无法调用能力");
  }

  const list = Array.isArray(args) ? args : args === undefined ? [] : [args];
  const raw = hostFn(path, JSON.stringify({ args: list }));
  const result = typeof raw === "string" ? JSON.parse(raw) : raw;
  if (!result || result.ok !== true) {
    throw new Error((result && result.message) || `能力调用失败：${path}`);
  }
  return result.value ?? null;
}
