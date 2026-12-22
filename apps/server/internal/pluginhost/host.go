package pluginhost

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"example.com/app/internal/ctxs"
	"example.com/app/internal/pkg/errs"
	"example.com/app/internal/pkg/response"
)

// pluginPrefix 是插件路由的统一前缀：/x/<插件名>/...
//
// 刻意与业务接口的 /api/v1 分开：插件不是业务接口，不进信封协议，
// 但它的失败也要能被前端与监控区分开（404 = 没装 / 503 = 装不上或跑挂了）。
const pluginPrefix = "/x/"

// Config 是插件宿主的配置。
type Config struct {
	// Dir 是插件产物目录：里面每个 <名字>.js 是一个插件。
	Dir string
	// HotReload 打开后定期检查产物目录，产物变了就重载对应插件。
	HotReload bool
	// ReloadInterval 是热重载的检查间隔（秒）。
	ReloadInterval int
	// Disabled 是被禁用的插件名；访问它们的路由回 404（与「没装」同义）。
	Disabled []string
}

// Host 管理插件产物的装载与路由。
type Host struct {
	cfg     Config
	log     *slog.Logger
	catalog *Catalog

	mu      sync.RWMutex
	entries map[string]*entry

	cancel    context.CancelFunc
	watchDone chan struct{}
}

// entry 是一个插件产物的运行时记录。
type entry struct {
	name string
	path string
	mod  time.Time
	size int64

	// inst 是已装载的实例；nil 表示还没装载（首次请求时装）。
	inst *Instance
	// loadErr 是装载失败的原因：记下来，避免每次请求都重试一遍装载。
	loadErr error
}

// New 建一个插件宿主。
//
// 目录不存在不是错误：模板的默认配置下服务端可以没有插件，
// 此时所有插件路由回 404，而不是启动失败。
func New(cfg Config, log *slog.Logger) (*Host, error) {
	if cfg.Dir == "" {
		cfg.Dir = "data/plugins"
	}
	if cfg.ReloadInterval <= 0 {
		cfg.ReloadInterval = 5
	}

	catalog, err := DefaultCatalog()
	if err != nil {
		return nil, err
	}

	h := &Host{
		cfg:     cfg,
		log:     log,
		catalog: catalog,
		entries: map[string]*entry{},
	}
	h.scan()

	if cfg.HotReload {
		ctx, cancel := context.WithCancel(context.Background())
		h.cancel = cancel
		h.watchDone = make(chan struct{})
		go h.watch(ctx)
	}

	return h, nil
}

// Handler 返回插件路由的处理器，挂在 /x/ 前缀下。
func (h *Host) Handler() http.Handler {
	return http.HandlerFunc(h.ServeHTTP)
}

// Close 停止热重载并卸载全部插件。
func (h *Host) Close() {
	if h.cancel != nil {
		h.cancel()
		<-h.watchDone
	}

	h.mu.Lock()
	entries := h.entries
	h.entries = map[string]*entry{}
	h.mu.Unlock()

	for _, e := range entries {
		if e.inst != nil {
			e.inst.Close()
		}
	}
}

// ServeHTTP 处理一次插件请求。
//
// 失败语义分三层，前端与监控据此区分：
//   - 没装 / 被禁用 → 404（路由不存在）
//   - 装不上 / 跑挂了 → 503（插件不可用）
//   - 能力被拒 → 403（权限不足）
func (h *Host) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name, path, ok := splitPluginPath(r.URL.Path)
	if !ok {
		h.fail(w, r, errs.ErrNotFound.WithMsg("插件路由不存在"))
		return
	}

	e := h.lookup(name)
	if e == nil {
		h.fail(w, r, errs.ErrNotFound.WithMsg("插件未安装或已禁用"))
		return
	}

	inst, err := h.instance(e)
	if err != nil {
		h.fail(w, r, errs.ErrPluginUnavailable)
		return
	}

	req, err := buildRequest(r, path)
	if err != nil {
		h.fail(w, r, errs.BadRequest("读取插件请求失败"))
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()

	res := inst.Call(ctx, req)
	switch {
	case res.Err != nil && errors.Is(res.Err, context.DeadlineExceeded):
		// 超时：插件卡住了（死循环或阻塞）。真实原因进日志，客户端只拿到超时。
		h.log.Warn("插件请求超时", "plugin", name, "timeout", requestTimeout)
		h.fail(w, r, errs.ErrTimeout)
	case res.Denied != nil:
		h.log.Warn("插件调用了未授权的能力", "plugin", name,
			"path", res.Denied.Path, "reason", res.Denied.Reason)
		h.fail(w, r, errs.ErrForbidden.WithMsg("插件无权调用该能力"))
	case res.Err != nil:
		h.log.Error("插件调用失败", "plugin", name, "err", res.Err)
		h.fail(w, r, errs.ErrPluginUnavailable)
	default:
		writeResponse(w, res.Response)
	}
}

// lookup 查一个插件产物；没装或被禁用时返回 nil。
func (h *Host) lookup(name string) *entry {
	for _, disabled := range h.cfg.Disabled {
		if disabled == name {
			return nil
		}
	}

	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.entries[name]
}

// instance 取出（必要时创建）插件实例。
func (h *Host) instance(e *entry) (*Instance, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if e.inst != nil {
		return e.inst, nil
	}
	if e.loadErr != nil {
		return nil, e.loadErr
	}

	src, err := os.ReadFile(e.path)
	if err != nil {
		e.loadErr = err
		return nil, err
	}
	e.inst = NewInstance(e.name, string(src), h.log, h.catalog)
	return e.inst, nil
}

// scan 扫描插件目录，把产物变化同步到内存里的记录。
func (h *Host) scan() {
	entries, err := os.ReadDir(h.cfg.Dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			h.log.Warn("读取插件目录失败", "dir", h.cfg.Dir, "err", err)
		}
		return
	}

	found := map[string]*entry{}
	for _, de := range entries {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".js") {
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue
		}
		name := strings.TrimSuffix(de.Name(), ".js")
		if name == "" {
			continue
		}
		found[name] = &entry{
			name: name,
			path: filepath.Join(h.cfg.Dir, de.Name()),
			mod:  info.ModTime(),
			size: info.Size(),
		}
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	// 产物没了：卸载对应实例（成对释放 VM 与句柄）。
	for name, old := range h.entries {
		if _, still := found[name]; still {
			continue
		}
		if old.inst != nil {
			old.inst.Close()
		}
		delete(h.entries, name)
		h.log.Info("插件产物已移除，卸载", "plugin", name)
	}

	for name, next := range found {
		old, exists := h.entries[name]
		if !exists {
			h.entries[name] = next
			h.log.Info("发现插件产物", "plugin", name)
			continue
		}
		if old.mod.Equal(next.mod) && old.size == next.size {
			continue
		}
		// 产物变了：关掉旧实例，下次请求重新装载（装载失败就是 503）。
		if old.inst != nil {
			old.inst.Close()
		}
		h.entries[name] = next
		h.log.Info("插件产物已更新", "plugin", name)
	}
}

// watch 定期检查产物目录，实现开发期热重载。
func (h *Host) watch(ctx context.Context) {
	defer close(h.watchDone)

	interval := time.Duration(h.cfg.ReloadInterval) * time.Second
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			h.scan()
		}
	}
}

// fail 写失败响应。
//
// 形状与其它接口一致（code / message / request_id）：前端不需要为插件路由
// 写第二套错误处理。真实原因只进日志，不进响应体。
func (h *Host) fail(w http.ResponseWriter, r *http.Request, err error) {
	response.Fail(w, h.log, ctxs.RequestInfo(r), err)
}

// buildRequest 把 HTTP 请求转成插件看到的结构。
//
// 顺序有讲究：先剥客户端自带的身份头，再注入可信身份——
// 插件拿到的身份头只可能来自宿主。
func buildRequest(r *http.Request, path string) (*Request, error) {
	stripIdentityHeaders(r.Header)

	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}

	headers := make(map[string]string, len(r.Header)+len(identityHeaders))
	for key := range r.Header {
		headers[key] = r.Header.Get(key)
	}

	identity := identityFrom(r.Context())
	identity.apply(headers)

	query := make(map[string]string, len(r.URL.Query()))
	for key, values := range r.URL.Query() {
		if len(values) > 0 {
			query[key] = values[0]
		}
	}

	return &Request{
		Method:   r.Method,
		Path:     path,
		Query:    query,
		Headers:  headers,
		Body:     string(body),
		Identity: identity,
	}, nil
}

// writeResponse 写插件的响应。
//
// 丢掉 Set-Cookie 与逐跳头：插件不是浏览器，不该借响应种会话 Cookie，
// 更不该伪造 Transfer-Encoding 这类由 HTTP 服务器负责的头。
func writeResponse(w http.ResponseWriter, resp *Response) {
	for key, value := range resp.Headers {
		if droppedHeader(key) {
			continue
		}
		w.Header().Set(key, value)
	}
	if resp.ContentType != "" && w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", resp.ContentType)
	}
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	}

	w.WriteHeader(resp.Status)
	_, _ = w.Write(resp.Body)
}

// droppedHeader 判断一个响应头是否要丢掉。
func droppedHeader(name string) bool {
	switch http.CanonicalHeaderKey(name) {
	case "Set-Cookie",
		"Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization",
		"Te", "Trailer", "Transfer-Encoding", "Upgrade", "Content-Length":
		return true
	default:
		return false
	}
}

// splitPluginPath 把 /x/<插件名>/<余下路径> 拆开。
//
// 拆不出来（路径不以 /x/ 开头、插件名为空）时返回 ok=false，调用方按 404 处理。
func splitPluginPath(path string) (name, rest string, ok bool) {
	if !strings.HasPrefix(path, pluginPrefix) {
		return "", "", false
	}
	remainder := strings.TrimPrefix(path, pluginPrefix)
	name, tail, _ := strings.Cut(remainder, "/")
	if name == "" {
		return "", "", false
	}
	if tail == "" {
		tail = "/"
	} else {
		// 插件看到的路径始终以 / 开头：/x/hello/a/b 对插件是 /a/b。
		tail = "/" + tail
	}
	return name, tail, true
}
