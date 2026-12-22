import { definePlugin } from "@sdk";

/**
 * 最小示例插件：读请求、调一个已授权能力、回 JSON。
 *
 * 它演示三件事，其余插件照这个形状写：
 *   1. permissions 里声明要用的能力路径（路径写错会在类型检查阶段报错）；
 *   2. setup(ctx) 里 ctx.request 是本次请求，ctx.identity 是宿主注入的可信身份；
 *   3. 返回 {status, headers, body}，body 是字符串时原样输出。
 */
export default definePlugin({
  name: "hello",
  version: "0.1.0",
  permissions: ["storage.read"],
  setup(ctx) {
    // storage 按插件隔离：这里的键只有 hello 插件自己看得见。
    const last = ctx.storage.read("hello.last_visit");

    return {
      status: 200,
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        plugin: "hello",
        method: ctx.request.method,
        path: ctx.request.path,
        user: ctx.identity.user_name,
        role: ctx.identity.role,
        last_visit: last,
      }),
    };
  },
});
