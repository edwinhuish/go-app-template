package pluginhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"modernc.org/quickjs"
)

// 宿主侧的硬限制。它们是常量而不是配置项：它们是安全边界，
// 改一个等于改对外行为（能跑多久的插件、能回多大的响应体）。
const (
	// requestTimeout 是单次插件请求的上限。
	//
	// 3 秒而不是更长：插件跑在宿主进程里，一个不返回的插件占住的是整条链路。
	// 死循环由引擎的中断回调抢占（SetEvalTimeout）+ 宿主看门狗（Interrupt）两道一起兜。
	requestTimeout = 3 * time.Second

	// maxResponseBytes 是插件响应体的上限，超过按运行故障处理。
	maxResponseBytes = 1 << 20 // 1MB

	// vmMemoryLimit 是单个 VM 的内存上限。
	vmMemoryLimit = 64 << 20 // 64MB

	// defaultMaxValueBytes 是 storage 单值上限的兜底值（目录里没写时用）。
	defaultMaxValueBytes = 64 << 10 // 64KB

	// closeGrace 是等待插件 worker 收尾的时长。
	closeGrace = 2 * time.Second
)

// 插件产物与宿主之间的约定名。
const (
	// manifestGlobal 是插件产物必须导出的清单全局变量。
	manifestGlobal = "__manifest"
	// handleGlobal 是插件产物必须导出的处理函数全局变量。
	handleGlobal = "__handle"
	// capGlobal 是宿主提供给插件的能力调用入口。
	capGlobal = "__cap"
)

// Manifest 是插件产物导出的清单。
//
// 清单是「声明即接口」的那份声明：插件说自己是谁、要什么能力，
// 宿主按能力目录核对后决定它实际能拿到什么。
type Manifest struct {
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	Permissions []string `json:"permissions"`
}

// Request 是交给插件的一次请求。
type Request struct {
	Method   string
	Path     string
	Query    map[string]string
	Headers  map[string]string
	Body     string
	Identity Identity
}

// Response 是插件给出的响应。
type Response struct {
	Status      int
	Headers     map[string]string
	Body        []byte
	ContentType string
}

// Denied 记录一次被拒绝的能力调用。
type Denied struct {
	// Path 是被拒绝的能力路径。
	Path string
	// Reason 是拒绝原因。
	Reason DenyReason
	// Message 是给插件看的中文说明。
	Message string
}

// Result 是一次插件调用的结果。
type Result struct {
	// Response 是插件给出的响应；调用失败时为 nil。
	Response *Response
	// Denied 非空表示这次调用里发生过能力拒绝。
	Denied *Denied
	// Err 是调用本身的错误（装载失败、JS 抛错、超时）。
	Err error
}

// LoadError 表示插件产物装载失败。
//
// 单独一种错误类型：装载失败与运行失败都回 503，但前者不该在每次请求时重试，
// 宿主要把它记下来（缓存住），免得一个坏插件把每次请求都拖慢一遍装载。
type LoadError struct{ Err error }

func (e *LoadError) Error() string { return "插件装载失败: " + e.Err.Error() }
func (e *LoadError) Unwrap() error { return e.Err }

// errInstanceClosed 表示实例已经被卸载。
var errInstanceClosed = errors.New("插件实例已卸载")

// Instance 是一个插件实例。
//
// **单 goroutine 亲和**：所有与 VM 的交互都发生在专属的 worker goroutine 上，
// 请求经 channel 投递过去。QuickJS 的 VM 不是并发安全的，而「一个插件一条 goroutine」
// 让插件状态（storage、句柄）有了唯一的归属者，不必到处加锁。
type Instance struct {
	name    string
	source  string
	log     *slog.Logger
	catalog *Catalog

	// granted 是这个插件实际拿到的能力路径（挂载期过滤的结果）。
	// 只在 worker goroutine 上读写。
	granted map[string]bool

	// denied 记录本次请求里发生的能力拒绝（挂载期放行、调用期才拦下来的那种）。
	// 只在 worker goroutine 上读写。
	denied *Denied

	// storageValues 是 storage 能力的存储：每个插件实例一份，天然按插件隔离。
	// 只在 worker goroutine 上读写。
	storageValues map[string][]byte

	// loadErr 是装载失败的缓存：装不上的插件不必每次请求都重试一遍装载。
	// 只在 worker goroutine 上读写。
	loadErr error

	// vm 是 QuickJS 运行时。它会被看门狗 goroutine 读到（为了打断 JS），
	// 所以用原子指针而不是普通字段。
	vm atomic.Pointer[quickjs.VM]

	// broken 置位表示这次请求把插件卡住了（超时），需要丢弃 VM 重新装载。
	broken atomic.Bool

	jobs chan *job
	stop chan struct{}
	done chan struct{}
	once sync.Once
}

type job struct {
	ctx    context.Context
	req    *Request
	result chan Result
}

// NewInstance 建一个插件实例并起它的 worker。
//
// 产物在这里只作为源码收下，不立即执行：装载（创建 VM、跑产物、读清单）
// 发生在第一次请求的 worker 上，失败时那个请求直接回 503。
func NewInstance(name, source string, log *slog.Logger, cat *Catalog) *Instance {
	i := &Instance{
		name:    name,
		source:  source,
		log:     log,
		catalog: cat,
		granted: map[string]bool{},
		jobs:    make(chan *job),
		stop:    make(chan struct{}),
		done:    make(chan struct{}),

		storageValues: map[string][]byte{},
	}
	go i.run()
	return i
}

// Name 返回插件名。
func (i *Instance) Name() string { return i.name }

// Close 卸载实例：停掉 worker，释放 VM 与句柄。
//
// 成对释放：worker 退出时关掉 VM，VM 里注册的能力回调随之失效。
// worker 还卡在 JS 里时先打断它——让它自己收尾比从旁边硬拆安全。
func (i *Instance) Close() {
	i.once.Do(func() { close(i.stop) })
	select {
	case <-i.done:
		return
	case <-time.After(closeGrace):
	}
	i.interrupt()
	select {
	case <-i.done:
	case <-time.After(closeGrace):
		i.log.Warn("插件 worker 未在时限内退出，VM 可能未释放", "plugin", i.name)
	}
}

// run 是实例的 worker 循环：所有 VM 交互都在这条 goroutine 上发生。
func (i *Instance) run() {
	defer close(i.done)
	for {
		select {
		case <-i.stop:
			i.closeVM()
			return
		case j := <-i.jobs:
			res := i.serve(j)
			j.result <- res
			// 超时把插件卡住了：丢掉 VM，下次请求重新装载。
			// 继续用那个被中断过的 VM 也能跑，但「卡住的插件」不该带着状态继续服务。
			if i.broken.Swap(false) {
				i.closeVM()
			}
		}
	}
}

// Call 把一次请求投给 worker，并等它的结果。
//
// ctx 到期就返回：调用方据此回 504。JS 侧由看门狗打断，worker 随后自己收尾。
func (i *Instance) Call(ctx context.Context, req *Request) Result {
	j := &job{ctx: ctx, req: req, result: make(chan Result, 1)}
	select {
	case i.jobs <- j:
	case <-ctx.Done():
		return Result{Err: ctx.Err()}
	case <-i.done:
		return Result{Err: errInstanceClosed}
	}

	select {
	case res := <-j.result:
		// ctx 到期与引擎的中断几乎同时发生，结果与 ctx.Done() 同时就绪时
		// select 会随机挑一个。所以这里再判一次：ctx 到期就是超时，
		// 不能因为「结果先到了」就把它算成别的错误。
		if err := ctx.Err(); err != nil {
			return Result{Err: err}
		}
		return res
	case <-ctx.Done():
		// JS 还卡着：置位 broken，让 worker 在这次调用结束后把 VM 丢掉重来。
		// 不这么做的话，同一个卡住的 VM 会把后面每个请求都拖到超时。
		i.broken.Store(true)
		i.interrupt()
		return Result{Err: ctx.Err()}
	}
}

// serve 在 worker 上处理一次请求。
func (i *Instance) serve(j *job) Result {
	if err := i.ensureLoaded(); err != nil {
		return Result{Err: err}
	}

	vm := i.vm.Load()
	if vm == nil {
		return Result{Err: &LoadError{Err: errors.New("插件运行时未就绪")}}
	}

	// 看门狗：到点打断 JS。
	//
	// 引擎自己那道（SetEvalTimeout）管的是「eval 期间超时」，宿主这道管的是
	// 「宿主回调里卡住」——两道的失效场景不同，所以都要有。
	deadline, ok := j.ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(requestTimeout)
	}
	timer := time.AfterFunc(time.Until(deadline), i.interrupt)
	defer timer.Stop()

	out, err := vm.Call(handleGlobal, i.buildCtx(j.req))

	// 能力拒绝先于其它结果判定：插件把异常吞了也算被拒——
	// 未授权的能力调用不能被插件自己「降级」成一次 200。
	denied := i.takeDenied()

	if err != nil {
		if isTimeoutError(err) {
			return Result{Err: context.DeadlineExceeded, Denied: denied}
		}
		return Result{Err: fmt.Errorf("插件执行失败: %w", err), Denied: denied}
	}

	resp, err := convertResponse(out)
	if err != nil {
		return Result{Err: err, Denied: denied}
	}
	if len(resp.Body) > maxResponseBytes {
		return Result{Err: fmt.Errorf("插件响应体 %d 字节，超过上限 %d 字节", len(resp.Body), maxResponseBytes), Denied: denied}
	}
	return Result{Response: resp, Denied: denied}
}

// isTimeoutError 判断一个 JS 错误是不是引擎的中断。
//
// 引擎的求值时限到了会抛出 "interrupted"，这是「插件跑太久」的信号，
// 应当按超时处理（504）而不是按运行故障（503）：前者是插件写得慢，
// 后者会让监控误以为插件坏了。
func isTimeoutError(err error) bool {
	var qjsErr *quickjs.Error
	if errors.As(err, &qjsErr) {
		return strings.Contains(qjsErr.Error(), "interrupted")
	}
	return false
}

// ensureLoaded 装载插件产物（只在 worker 上调用）。
func (i *Instance) ensureLoaded() error {
	if i.vm.Load() != nil {
		return nil
	}
	if i.loadErr != nil {
		return i.loadErr
	}

	vm, manifest, err := i.load()
	if err != nil {
		i.loadErr = &LoadError{Err: err}
		return i.loadErr
	}

	// 挂载期过滤：插件声明的权限收敛成目录里登记过的路径。
	granted, rejected := i.catalog.Filter(manifest.Permissions)
	for _, path := range rejected {
		i.log.Warn("插件声明了未登记的能力路径，已忽略",
			"plugin", i.name, "path", path)
	}
	i.granted = make(map[string]bool, len(granted))
	for _, path := range granted {
		i.granted[path] = true
	}

	i.vm.Store(vm)
	i.log.Info("插件已装载", "plugin", i.name, "version", manifest.Version,
		"permissions", granted)
	return nil
}

// load 创建 VM、跑产物、读清单。
func (i *Instance) load() (*quickjs.VM, *Manifest, error) {
	vm, err := quickjs.NewVM()
	if err != nil {
		return nil, nil, fmt.Errorf("创建 QuickJS 运行时: %w", err)
	}
	loaded := false
	defer func() {
		if !loaded {
			_ = vm.Close()
		}
	}()

	// 引擎侧的时限：所有进入 JS 的调用（Eval / Call）都在这个时限内。
	if err := vm.SetEvalTimeout(requestTimeout); err != nil {
		return nil, nil, fmt.Errorf("设置求值时限: %w", err)
	}
	vm.SetMemoryLimit(vmMemoryLimit)

	if err := vm.RegisterHostFunc(capGlobal, i.bridge); err != nil {
		return nil, nil, fmt.Errorf("注册能力回调: %w", err)
	}

	if _, err := vm.Eval(i.source, quickjs.EvalGlobal); err != nil {
		return nil, nil, fmt.Errorf("执行插件产物: %w", err)
	}

	manifest, err := readManifest(vm)
	if err != nil {
		return nil, nil, err
	}
	if manifest.Name != i.name {
		return nil, nil, fmt.Errorf("产物清单里的插件名 %q 与产物文件名 %q 不一致", manifest.Name, i.name)
	}

	loaded = true
	return vm, manifest, nil
}

// closeVM 释放 VM。只在 worker 上调用。
//
// 同时清掉装载失败的缓存：超时后重新装载时，产物可能已经被修好了。
func (i *Instance) closeVM() {
	if vm := i.vm.Swap(nil); vm != nil {
		_ = vm.Close()
	}
	i.loadErr = nil
}

// interrupt 打断正在跑的 JS。
//
// Interrupt 允许从任意 goroutine 调用，这里由看门狗触发——worker 正卡在 JS 里，
// 自己出不来。
func (i *Instance) interrupt() {
	if vm := i.vm.Load(); vm != nil {
		vm.Interrupt()
	}
}

// takeDenied 取出并清空本次请求记录的能力拒绝。
func (i *Instance) takeDenied() *Denied {
	d := i.denied
	i.denied = nil
	return d
}

// buildCtx 构造交给插件的上下文。
//
// 这里是「结构化传值」的落点：请求与身份都是普通 JSON 可表达的数据，
// 插件拿到的就是普通对象，不需要自己解析分隔符拼装的字符串。
func (i *Instance) buildCtx(req *Request) map[string]any {
	headers := make(map[string]any, len(req.Headers))
	for k, v := range req.Headers {
		headers[k] = v
	}
	query := make(map[string]any, len(req.Query))
	for k, v := range req.Query {
		query[k] = v
	}
	granted := make([]any, 0, len(i.granted))
	for path := range i.granted {
		granted = append(granted, path)
	}
	sort.Slice(granted, func(a, b int) bool { return granted[a].(string) < granted[b].(string) })

	return map[string]any{
		"request": map[string]any{
			"method":  req.Method,
			"path":    req.Path,
			"query":   query,
			"headers": headers,
			"body":    req.Body,
		},
		"identity": map[string]any{
			"user_id":   req.Identity.UserID,
			"user_name": req.Identity.UserName,
			"role":      req.Identity.Role,
			"team_id":   req.Identity.TeamID,
		},
		"granted": granted,
	}
}

// readManifest 从 VM 的全局对象里读插件清单。
func readManifest(vm *quickjs.VM) (*Manifest, error) {
	atom, err := vm.NewAtom(manifestGlobal)
	if err != nil {
		return nil, fmt.Errorf("准备读取插件清单: %w", err)
	}
	val, err := vm.GetProperty(vm.GlobalObject(), atom)
	if err != nil {
		return nil, fmt.Errorf("读取插件清单 %s: %w", manifestGlobal, err)
	}
	obj, ok := val.(*quickjs.Object)
	if !ok {
		return nil, fmt.Errorf("插件产物没有导出 %s", manifestGlobal)
	}
	var m Manifest
	if err := obj.Into(&m); err != nil {
		return nil, fmt.Errorf("解析插件清单: %w", err)
	}
	if m.Name == "" {
		return nil, errors.New("插件清单缺少 name")
	}
	if m.Version == "" {
		m.Version = "0.0.0"
	}
	return &m, nil
}

// convertResponse 把插件的返回值翻成 HTTP 响应。
//
// 插件可以给两种形状：
//   - 响应信封 {status?, headers?, body?}：body 是字符串时原样输出，
//     是对象/数组时按 JSON 编码；
//   - 其它任何值：当作 200 的 JSON 响应体。
//
// 不用分隔符拼字符串：分隔符方案一旦响应体里出现那个字符就会解析错，
// 而结构化传值没有这个问题。
func convertResponse(out any) (*Response, error) {
	switch v := out.(type) {
	case nil:
		return &Response{Status: http.StatusOK, Body: nil}, nil
	case string:
		return &Response{
			Status:      http.StatusOK,
			Body:        []byte(v),
			ContentType: "text/plain; charset=utf-8",
		}, nil
	case *quickjs.Object:
		return convertObjectResponse(v)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("序列化插件响应: %w", err)
		}
		return &Response{
			Status:      http.StatusOK,
			Body:        b,
			ContentType: "application/json; charset=utf-8",
		}, nil
	}
}

// convertObjectResponse 翻对象形状的插件返回值。
func convertObjectResponse(obj *quickjs.Object) (*Response, error) {
	var fields map[string]json.RawMessage
	if err := obj.Into(&fields); err != nil {
		return nil, fmt.Errorf("解析插件响应: %w", err)
	}
	_, hasStatus := fields["status"]
	_, hasBody := fields["body"]
	if !hasStatus && !hasBody {
		b, err := json.Marshal(obj)
		if err != nil {
			return nil, fmt.Errorf("序列化插件响应: %w", err)
		}
		return &Response{
			Status:      http.StatusOK,
			Body:        b,
			ContentType: "application/json; charset=utf-8",
		}, nil
	}

	var env struct {
		Status  int               `json:"status"`
		Headers map[string]string `json:"headers"`
		Body    json.RawMessage   `json:"body"`
	}
	if err := obj.Into(&env); err != nil {
		return nil, fmt.Errorf("解析插件响应信封: %w", err)
	}

	status := env.Status
	if status == 0 {
		status = http.StatusOK
	}
	if status < 100 || status > 599 {
		return nil, fmt.Errorf("插件返回了非法状态码 %d", status)
	}

	resp := &Response{Status: status, Headers: env.Headers}
	if len(env.Body) > 0 {
		var asString string
		if err := json.Unmarshal(env.Body, &asString); err == nil {
			resp.Body = []byte(asString)
		} else {
			resp.Body = env.Body
		}
	}
	return resp, nil
}
