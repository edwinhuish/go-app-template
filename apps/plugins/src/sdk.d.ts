// 本文件由 `plugin-cli types` 生成，请勿手改。
// 重新生成：仓库根目录 `task types:sync`。
// 源：能力目录（capabilities.json）——能力路径以它为准。

/** 已登记的能力路径。写错路径会在类型检查阶段直接报错。 */
export type Permission = 'storage.read' | 'storage.write';

/** 插件收到的请求。 */
export interface PluginRequest {
  method: string;
  path: string;
  query: Record<string, string>;
  headers: Record<string, string>;
  body: string;
}

/** 宿主注入的可信身份（客户端自带的同名头已被剥掉）。 */
export interface PluginIdentity {
  user_id: string;
  user_name: string;
  role: string;
  team_id: string;
}

/** 插件给出的响应。body 是字符串时原样输出，否则按 JSON 编码。 */
export interface PluginResponse {
  status?: number;
  headers?: Record<string, string>;
  body?: string | object | unknown[];
}

/** 按插件隔离的键值存储 能力（单值上限 65536 字节）。 */
export interface StorageCapability {
  read(key: string): string | null;
  write(key: string, value: string): void;
}

/** 插件上下文。 */
export interface PluginContext {
  request: PluginRequest;
  identity: PluginIdentity;
  /** 这个插件实际拿到的能力路径。 */
  granted: readonly Permission[];
  storage: StorageCapability;
}

/** 插件定义。permissions 只能取已登记的能力路径。 */
export interface PluginDefinition {
  name: string;
  version: string;
  permissions: readonly Permission[];
  setup(ctx: PluginContext): PluginResponse;
}

/** definePlugin 的签名。 */
export type DefinePlugin = (def: PluginDefinition) => PluginDefinition;

export declare function definePlugin(def: PluginDefinition): PluginDefinition;
