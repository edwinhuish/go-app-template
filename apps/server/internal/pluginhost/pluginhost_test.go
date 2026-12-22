package pluginhost_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"example.com/app/internal/ctxs"
	"example.com/app/internal/pkg/errs"
	"example.com/app/internal/pluginhost"
)

// 测试用的宿主日志：全部丢弃，免得测试输出被插件日志刷屏。
func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// newHost 建一个宿主，产物目录里只放给定的插件源码。
func newHost(t *testing.T, files map[string]string) *pluginhost.Host {
	t.Helper()

	dir := t.TempDir()
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name+".js"), []byte(src), 0o600); err != nil {
			t.Fatalf("写插件产物 %s: %v", name, err)
		}
	}

	host, err := pluginhost.New(pluginhost.Config{Dir: dir}, testLogger())
	if err != nil {
		t.Fatalf("建宿主: %v", err)
	}
	t.Cleanup(host.Close)
	return host
}

// call 走一次插件路由，返回状态码与响应体。
//
// 插件成功时返回自己的 JSON（宿主原样透传），失败时返回统一错误信封，
// 所以这里的 map 两种形状都可能出现，用例按需要取字段。
func call(t *testing.T, host *pluginhost.Host, path string, headers map[string]string) (int, map[string]any) {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	host.ServeHTTP(rec, req)

	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应体 %q: %v", rec.Body.String(), err)
	}
	return rec.Code, body
}

// helloSource 是最小可用插件：回显请求头与身份。
const helloSource = `
globalThis.__manifest = { name: "hello", version: "0.1.0", permissions: [] };
globalThis.__handle = function (ctx) {
  return {
    status: 200,
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ headers: ctx.request.headers, identity: ctx.identity })
  };
};
`

// TestPluginRouteNotFound 未安装的插件回 404，而不是 503：
// 「路由不存在」与「插件坏了」必须能被前端与监控区分开。
func TestPluginRouteNotFound(t *testing.T) {
	host := newHost(t, map[string]string{"hello": helloSource})

	status, body := call(t, host, "/x/missing/", nil)
	if status != http.StatusNotFound {
		t.Fatalf("未安装插件的状态码 = %d，期望 404", status)
	}
	if code, _ := body["code"].(float64); int(code) != int(errs.CodeNotFound) {
		t.Fatalf("未安装插件的错误码 = %v，期望 %d", body["code"], errs.CodeNotFound)
	}
}

// TestPluginDisabledIsNotFound 被禁用的插件与没装一样回 404。
func TestPluginDisabledIsNotFound(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hello.js"), []byte(helloSource), 0o600); err != nil {
		t.Fatalf("写插件产物: %v", err)
	}
	host, err := pluginhost.New(pluginhost.Config{Dir: dir, Disabled: []string{"hello"}}, testLogger())
	if err != nil {
		t.Fatalf("建宿主: %v", err)
	}
	t.Cleanup(host.Close)

	status, _ := call(t, host, "/x/hello/", nil)
	if status != http.StatusNotFound {
		t.Fatalf("被禁用插件的状态码 = %d，期望 404", status)
	}
}

// TestPluginLoadFailureIs503 装载失败的插件回 503：
// 路由在，但服务不可用，与 404 的语义分开。
func TestPluginLoadFailureIs503(t *testing.T) {
	host := newHost(t, map[string]string{"broken": "globalThis.__manifest = { name: 'broken' }; throw new Error('boom')"})

	status, body := call(t, host, "/x/broken/", nil)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("装载失败的状态码 = %d，期望 503", status)
	}
	if code, _ := body["code"].(float64); int(code) != int(errs.CodePluginUnavailable) {
		t.Fatalf("装载失败的错误码 = %v，期望 %d", body["code"], errs.CodePluginUnavailable)
	}
}

// TestInfiniteLoopIsInterrupted 死循环必须被中断，并且只花掉单次请求的时限。
//
// 这是插件宿主存在的理由：插件跑在宿主进程里，一个不返回的插件能拖垮整条链路。
// 没有中断机制时，这里会一直挂到测试超时。
func TestInfiniteLoopIsInterrupted(t *testing.T) {
	const loopSource = `
globalThis.__manifest = { name: "loop", version: "0.1.0", permissions: [] };
globalThis.__handle = function (ctx) { while (true) {} };
`
	host := newHost(t, map[string]string{"loop": loopSource})

	start := time.Now()
	status, body := call(t, host, "/x/loop/", nil)
	elapsed := time.Since(start)

	if status != http.StatusGatewayTimeout {
		t.Fatalf("死循环的状态码 = %d，期望 504（响应 %v）", status, body)
	}
	// 单次请求时限 3 秒；留一倍余量给调度抖动。
	if elapsed > 6*time.Second {
		t.Fatalf("死循环被中断耗时 %v，超过 6 秒", elapsed)
	}
}

// TestUnauthorizedCapabilityIsBlocked 未声明的能力在调用期被拦下来。
//
// 挂载期过滤只决定「这个插件拿得到哪些能力」；调用期还要再判一次，
// 否则插件在运行时拼出来的路径就能绕过声明。
func TestUnauthorizedCapabilityIsBlocked(t *testing.T) {
	const source = `
globalThis.__manifest = { name: "cap", version: "0.1.0", permissions: [] };
globalThis.__handle = function (ctx) {
  var r = globalThis.__cap("storage.read", JSON.stringify({ args: ["k"] }));
  return { status: 200, body: r };
};
`
	host := newHost(t, map[string]string{"cap": source})

	status, body := call(t, host, "/x/cap/", nil)
	if status != http.StatusForbidden {
		t.Fatalf("未授权能力的状态码 = %d，期望 403（响应 %v）", status, body)
	}
	if code, _ := body["code"].(float64); int(code) != int(errs.CodeForbidden) {
		t.Fatalf("未授权能力的错误码 = %v，期望 %d", body["code"], errs.CodeForbidden)
	}
}

// TestReservedCapabilityIsBlocked 保留字（fs / exec / websocket）即使被声明也拿不到。
func TestReservedCapabilityIsBlocked(t *testing.T) {
	const source = `
globalThis.__manifest = { name: "cap", version: "0.1.0", permissions: ["fs.read"] };
globalThis.__handle = function (ctx) {
  var r = globalThis.__cap("fs.read", JSON.stringify({ args: ["k"] }));
  return { status: 200, body: r };
};
`
	host := newHost(t, map[string]string{"cap": source})

	status, _ := call(t, host, "/x/cap/", nil)
	if status != http.StatusForbidden {
		t.Fatalf("保留字能力的状态码 = %d，期望 403", status)
	}
}

// TestDeclaredCapabilityWorks 声明过的能力可用，storage 按插件隔离。
func TestDeclaredCapabilityWorks(t *testing.T) {
	const source = `
globalThis.__manifest = { name: "cap", version: "0.1.0", permissions: ["storage.write", "storage.read"] };
globalThis.__handle = function (ctx) {
  globalThis.__cap("storage.write", JSON.stringify({ args: ["k", "v"] }));
  var r = globalThis.__cap("storage.read", JSON.stringify({ args: ["k"] }));
  return { status: 200, body: r };
};
`
	host := newHost(t, map[string]string{"cap": source})

	status, body := call(t, host, "/x/cap/", nil)
	if status != http.StatusOK {
		t.Fatalf("已授权能力的状态码 = %d，期望 200（响应 %v）", status, body)
	}
	value, _ := body["value"].(string)
	if value != "v" {
		t.Fatalf("storage.read 返回 %q，期望 %q", value, "v")
	}
}

// TestIdentityHeadersAreStripped 客户端自带的身份头必须被剥掉，
// 换成宿主注入的可信身份。
//
// 不剥的后果：任何人都能靠请求头把自己伪装成管理员。
func TestIdentityHeadersAreStripped(t *testing.T) {
	host := newHost(t, map[string]string{"hello": helloSource})

	status, body := call(t, host, "/x/hello/", map[string]string{
		"X-User-Id":   "999",
		"X-User-Name": "attacker",
		"X-User-Role": "admin",
		"X-Team-Id":   "team-1",
		"X-Custom":    "keep",
	})
	if status != http.StatusOK {
		t.Fatalf("状态码 = %d，期望 200（响应 %v）", status, body)
	}

	headers, _ := body["headers"].(map[string]any)
	if got, _ := headers[pluginhost.HeaderUserRole].(string); got != "" {
		t.Fatalf("X-User-Role = %q，期望为空（客户端自带的身份头必须被剥掉）", got)
	}
	if got, _ := headers[pluginhost.HeaderUserID].(string); got != "" {
		t.Fatalf("X-User-Id = %q，期望为空", got)
	}
	if got, _ := headers["X-Custom"].(string); got != "keep" {
		t.Fatalf("X-Custom = %q，期望 keep（普通请求头不受影响）", got)
	}
}

// TestIdentityComesFromContext 登录身份由宿主注入，而不是客户端请求头。
func TestIdentityComesFromContext(t *testing.T) {
	host := newHost(t, map[string]string{"hello": helloSource})

	req := httptest.NewRequest(http.MethodGet, "/x/hello/", nil)
	req.Header.Set(pluginhost.HeaderUserRole, "admin")
	// 身份放在请求上下文里：与中间件写入的位置一致。
	req = req.WithContext(ctxs.WithActor(req.Context(), &ctxs.Principal{
		UserID:   7,
		Username: "alice",
		Role:     "user",
	}))
	rec := httptest.NewRecorder()
	host.ServeHTTP(rec, req)

	var decoded map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("解析响应体: %v", err)
	}
	headers, _ := decoded["headers"].(map[string]any)
	if got, _ := headers[pluginhost.HeaderUserName].(string); got != "alice" {
		t.Fatalf("X-User-Name = %q，期望 alice（宿主注入的可信身份）", got)
	}
	if got, _ := headers[pluginhost.HeaderUserRole].(string); got != "user" {
		t.Fatalf("X-User-Role = %q，期望 user（客户端带的 admin 已被覆盖）", got)
	}
}

// TestCatalogLookupIsExact 能力目录只认逐字精确的路径，通配符一律不认。
func TestCatalogLookupIsExact(t *testing.T) {
	catalog, err := pluginhost.DefaultCatalog()
	if err != nil {
		t.Fatalf("读能力目录: %v", err)
	}

	if _, reason := catalog.Lookup("storage.read"); reason != pluginhost.DenyNone {
		t.Fatalf("storage.read 的查找结果 = %v，期望命中", reason)
	}
	for _, path := range []string{"storage.*", "*", "storage", "storage.read.extra", "fs.read", "exec.run"} {
		if _, reason := catalog.Lookup(path); reason == pluginhost.DenyNone {
			t.Fatalf("路径 %q 不该命中能力目录", path)
		}
	}
}
