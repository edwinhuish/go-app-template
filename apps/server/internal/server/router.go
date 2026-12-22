// Package server 负责组装 huma 引擎、路由表与中间件链。
//
// 路由集中在这一处定义，方便一眼看清 API 全貌；handler 本身不关心自己被挂在哪个路径下。
// 每注册一条路由，OpenAPI 文档里就同步多出一条：契约与路由是同一个动作，
// 不存在「代码里加了接口、文档忘了改」这种中间状态。
package server

import (
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"example.com/app/internal/config"
	"example.com/app/internal/handler"
	"example.com/app/internal/server/humaframe"
	"example.com/app/internal/server/middleware"
)

// Handlers 汇总所有 HTTP handler，由 bootstrap 注入。
//
// 显式字段而不是 map 或反射：少一个 handler 编译期就会报错，
// 而 map 要等到运行到那条路由才发现是 nil。
type Handlers struct {
	Auth *handler.AuthHandler
	Note *handler.NoteHandler
	User *handler.UserHandler
}

const (
	// bodyLimitBytes 是单个请求体的兜底上限。取 8MB：普通 JSON 接口远用不到，
	// 而它挡住的是「几 GB 的 POST 把内存吃光」这类请求。
	bodyLimitBytes = 8 << 20

	// requestTimeout 是单个请求的处理上限。
	// 卡住时早点返回 504，比让浏览器转到超时更好查——日志里会留下带 request_id 的记录。
	requestTimeout = 30 * time.Second

	// loginRateLimit / loginRateWindow 是登录接口按调用方 IP 的限流窗口。
	// 取 20 次/分钟：正常人手误远达不到，而每次登录要跑一次 bcrypt（约 60ms），
	// 20 次意味着单个 IP 每分钟最多消耗约 1.2s CPU。
	loginRateLimit  int64 = 20
	loginRateWindow       = time.Minute

	// securitySchemeBearer 是 spec 里鉴权方案的键名，路由与组件必须用同一个。
	securitySchemeBearer = "bearerAuth"

	// errorSchemaName 是失败响应共用的 schema 组件名。
	// 所有失败响应（业务错误与框架错误）都是 {code,message,request_id}，
	// 文档里用 $ref 指向同一个组件：改一处字段，43 处失败响应一起生效。
	errorSchemaName = "ErrorBody"
)

// Server 是 HTTP 层的成品：路由已注册、中间件已串好，对外只暴露 Handler()。
//
// 刻意不把 mux 传出去：能拿到它就等于能绕过这里再注册一条路由，
// 而那条路由不会有 OpenAPI 描述——「完全 code-first」的那点保证就破了。
type Server struct {
	handler http.Handler
}

// Handler 返回可直接交给 http.Server 的处理器。
func (s *Server) Handler() http.Handler { return s.handler }

// New 构建整套 HTTP 层。
//
// version 只用于文档里的版本号，与二进制自己的 -version 同源。
// plugins 是插件路由的处理器（/x/<插件名>/...），传 nil 表示不挂载插件路由。
func New(
	cfg *config.Config, log *slog.Logger, auth middleware.TokenVerifier,
	limiter middleware.Limiter, h Handlers, version string, plugins http.Handler,
) *Server {
	mux := http.NewServeMux()

	humaframe.InstallErrorMapping()
	// 文档路由：release/prod 不注册（对外接口集合与无文档时一致）。
	// huma 的 OpenAPIPath 自动补 .json：/openapi → /openapi.json。
	openapiPath, docsPath := "", ""
	if docsEnabled(cfg) {
		openapiPath, docsPath = "/openapi", "/docs"
	}
	humaAPI := humago.New(mux, humaframe.Config(cfg.App.Name+" API", version, openapiPath, docsPath))

	registerRoutes(humaAPI, log, h, auth, limiter)

	// 插件路由：/x/<插件名>/...。挂 mux 而非 huma——插件不是业务接口，
	// 不进 OpenAPI；它的失败语义（404 未安装 / 503 不可用）也不走信封协议。
	// 仍然要鉴权：身份头由宿主注入，插件拿到的身份必须可信。
	if plugins != nil {
		mux.Handle("/x/", middleware.Auth(auth)(plugins))
	}

	if docsEnabled(cfg) {
		// 注册完路由才能补错误 schema：所有失败响应指向同一个组件。
		// 成功信封不需要补——Output.Body 本来就是 humaframe.Envelope，
		// schema 与真实响应同源。
		installErrorSchema(humaAPI.OpenAPI())
	}

	// 兜底处理器直接挂在 mux 上，不走 huma：它是基础设施而不是业务接口，
	// 不该出现在文档里，也不该占用一个 operation。注册顺序放在最后，是为了
	// 让它能看到全部已注册的路径——区分 404 与 405 要靠这份路径集合。
	mux.Handle("/", notFound(newRouteIndex(humaAPI.OpenAPI().Paths)))

	return &Server{
		handler: middleware.Chain(
			// 顺序有讲究：
			//   - RequestID 最外层，后面所有日志（含访问日志）才带得上它；
			//   - AccessLog 在 Recovery 外面，panic 时它仍在正常的返回路径上，
			//     访问日志不会因为一次 panic 整条消失；
			//   - Recovery 包住业务链路，panic 时由它决定「补 500」还是「断开连接」。
			middleware.RequestID(),
			middleware.AccessLog(log),
			middleware.Recovery(log),
			middleware.CORS(cfg.HTTP.CORSOrigins),
			middleware.BodyLimit(bodyLimitBytes),
			middleware.RequestTimeout(requestTimeout),
		)(mux),
	}
}

// docsEnabled 报告是否暴露 OpenAPI 文档。
func docsEnabled(cfg *config.Config) bool {
	return cfg.HTTP.Mode != "release" && !cfg.IsProd()
}

// registerRoutes 注册全部路由。
//
// 每条路由的选项里同时写着「谁能调」与「会怎么失败」：
// 权限漏写等于开了一条公开接口，失败码漏写等于文档少一页——
// 两者都靠这一处集中表达，而不是散在 handler 里。
func registerRoutes(
	api huma.API, log *slog.Logger, h Handlers,
	auth middleware.TokenVerifier, limiter middleware.Limiter,
) {
	// huma 侧的中间件形态：Operation.Middlewares 包住「解析 + 校验 + handler」
	// 全流程（决策 D）——鉴权与限流必须先于读体发生，auth 失败时请求体根本
	// 不会被解析。现有中间件是 net/http 形态（func(http.Handler) http.Handler），
	// 在这里桥接：拒绝路径（401/403/429）中间件自己写完响应就返回，我们不调
	// huma 的 next，解析阶段根本不会执行；放行路径中间件带着注入了身份的
	// request 调哨兵 handler，把改写过的 ctx 通过 huma.WithContext 带回下游
	// ——ctxs 的身份读写只有一份，handler 侧 ActorFrom 照常取到。
	humaMW := func(next func(http.Handler) http.Handler) func(huma.Context, func(huma.Context)) {
		return func(hctx huma.Context, hnext func(huma.Context)) {
			r, w := humago.Unwrap(hctx)
			var carried *http.Request
			next(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
				carried = req
			})).ServeHTTP(w, r)
			if carried != nil {
				hnext(huma.WithContext(hctx, carried.Context()))
			}
		}
	}

	// 文档侧：security 声明与失败码逐条写在 operation 上。响应体统一是
	// humaframe.Envelope（成功）与 ErrorBody（失败），schema 与真实响应同源。
	humaSecurity := []map[string][]string{{securitySchemeBearer: {}}}
	humaAuthMW := huma.Middlewares{humaMW(middleware.Auth(auth))}

	// 管理端：先校验令牌、再校验角色，所以 Auth 写在前面（外层）。
	adminOnlyMW := huma.Middlewares{
		humaMW(middleware.Auth(auth)),
		humaMW(middleware.RequireAdmin()),
	}

	// 登录是唯一一个「未登录也能触发 CPU 密集操作」的接口，单独按 IP 限流：
	// 按用户名锁定拦得住「猜同一个账号」，拦不住「换着用户名刷」。
	loginGuardHuma := huma.Middlewares{
		humaMW(middleware.RateLimit(log, limiter, "login", loginRateLimit, loginRateWindow)),
	}

	humaframe.Register(api, huma.Operation{
		OperationID: "health", Method: http.MethodGet, Path: "/healthz",
		Summary: "存活检查", Tags: []string{"system"},
		// 不声明成功码（huma 按输出类型补 200），但显式声明失败码，
		// 否则 huma 会补一个 default 的 RFC7807 ErrorModel——契约里没有这个形状。
		Responses: map[string]*huma.Response{
			"500": humaErrResponse(http.StatusInternalServerError),
			"504": humaErrResponse(http.StatusGatewayTimeout),
		},
	}, handler.Health)

	humaframe.Register(api, huma.Operation{
		OperationID: "login", Method: http.MethodPost, Path: "/api/v1/auth/login",
		Summary: "账号密码登录", Tags: []string{"auth"},
		Security:    humaSecurity,
		Middlewares: loginGuardHuma,
		Responses: map[string]*huma.Response{
			"200": {Description: successResponseDescription},
			"400": humaErrResponse(http.StatusBadRequest),
			"401": humaErrResponse(http.StatusUnauthorized),
			"403": humaErrResponse(http.StatusForbidden),
			"429": humaErrResponse(http.StatusTooManyRequests),
			"500": humaErrResponse(http.StatusInternalServerError),
			"504": humaErrResponse(http.StatusGatewayTimeout),
		},
	}, h.Auth.Login)

	humaframe.Register(api, huma.Operation{
		OperationID: "getProfile", Method: http.MethodGet, Path: "/api/v1/auth/profile",
		Summary: "当前登录身份", Tags: []string{"auth"},
		Security:    humaSecurity,
		Middlewares: humaAuthMW,
		Responses: map[string]*huma.Response{
			"200": {Description: successResponseDescription},
			"401": humaErrResponse(http.StatusUnauthorized),
			"403": humaErrResponse(http.StatusForbidden),
			"500": humaErrResponse(http.StatusInternalServerError),
			"504": humaErrResponse(http.StatusGatewayTimeout),
		},
	}, h.Auth.Profile)

	humaframe.Register(api, huma.Operation{
		OperationID: "logout", Method: http.MethodPost, Path: "/api/v1/auth/logout",
		Summary: "登出并失效当前会话", Tags: []string{"auth"},
		Security:    humaSecurity,
		Middlewares: humaAuthMW,
		Responses: map[string]*huma.Response{
			"200": {Description: successResponseDescription},
			"401": humaErrResponse(http.StatusUnauthorized),
			"403": humaErrResponse(http.StatusForbidden),
			"500": humaErrResponse(http.StatusInternalServerError),
			"504": humaErrResponse(http.StatusGatewayTimeout),
		},
	}, h.Auth.Logout)

	// 422（huma 校验默认）在 P3 起取代了旧校验器的 400/40001，属于契约变更。
	// noteErr 不声明成功码：GET/PUT/DELETE 是 200、POST 是 201（DefaultStatus），
	// 由 huma 按输出类型补全成功响应的 schema。
	noteErr := func(codes ...int) map[string]*huma.Response {
		res := map[string]*huma.Response{
			"401": humaErrResponse(http.StatusUnauthorized),
			"403": humaErrResponse(http.StatusForbidden),
			"422": humaErrResponse(http.StatusUnprocessableEntity),
			"500": humaErrResponse(http.StatusInternalServerError),
			"504": humaErrResponse(http.StatusGatewayTimeout),
		}
		for _, c := range codes {
			res[strconv.Itoa(c)] = humaErrResponse(c)
		}
		return res
	}

	humaframe.Register(api, huma.Operation{
		OperationID: "listNotes", Method: http.MethodGet, Path: "/api/v1/notes",
		Summary: "分页查询示例记录", Tags: []string{"note"},
		Security:    humaSecurity,
		Middlewares: humaAuthMW,
		Responses:   noteErr(http.StatusNotFound),
	}, h.Note.List)

	// 201 由 default 声明：状态码属于 HTTP 语义，信封文案不变。
	humaframe.Register(api, huma.Operation{
		OperationID: "createNote", Method: http.MethodPost, Path: "/api/v1/notes",
		Summary: "新建示例记录", Tags: []string{"note"},
		Security:      humaSecurity,
		Middlewares:   humaAuthMW,
		DefaultStatus: http.StatusCreated,
		Responses: func() map[string]*huma.Response {
			res := noteErr(http.StatusConflict)
			res["201"] = &huma.Response{Description: successResponseDescription}
			return res
		}(),
	}, h.Note.Create)

	humaframe.Register(api, huma.Operation{
		OperationID: "getNote", Method: http.MethodGet, Path: "/api/v1/notes/{id}",
		Summary: "按 ID 查询示例记录", Tags: []string{"note"},
		Security:    humaSecurity,
		Middlewares: humaAuthMW,
		Responses:   noteErr(http.StatusNotFound),
	}, h.Note.Get)

	humaframe.Register(api, huma.Operation{
		OperationID: "updateNote", Method: http.MethodPut, Path: "/api/v1/notes/{id}",
		Summary: "更新示例记录（可选乐观锁）", Tags: []string{"note"},
		Security:    humaSecurity,
		Middlewares: humaAuthMW,
		Responses:   noteErr(http.StatusNotFound, http.StatusConflict),
	}, h.Note.Update)

	humaframe.Register(api, huma.Operation{
		OperationID: "deleteNote", Method: http.MethodDelete, Path: "/api/v1/notes/{id}",
		Summary: "软删除示例记录", Tags: []string{"note"},
		Security:    humaSecurity,
		Middlewares: humaAuthMW,
		Responses:   noteErr(http.StatusNotFound),
	}, h.Note.Delete)

	humaframe.Register(api, huma.Operation{
		OperationID: "listUsers", Method: http.MethodGet, Path: "/api/v1/users",
		Summary: "账号目录（仅管理员）", Tags: []string{"user"},
		Security:    humaSecurity,
		Middlewares: adminOnlyMW,
		Responses: map[string]*huma.Response{
			"200": {Description: successResponseDescription},
			"400": humaErrResponse(http.StatusBadRequest),
			"401": humaErrResponse(http.StatusUnauthorized),
			"403": humaErrResponse(http.StatusForbidden),
			"500": humaErrResponse(http.StatusInternalServerError),
			"504": humaErrResponse(http.StatusGatewayTimeout),
		},
	}, h.User.List)
}

// errorResponseDescriptions 是各失败状态码在文档里的口径，与 pkg/errs 的码表一致。
var errorResponseDescriptions = map[int]string{
	http.StatusBadRequest:            "参数错误（code 40001）：绑定失败或业务校验不通过",
	http.StatusUnauthorized:          "未登录或登录态失效（code 40101）",
	http.StatusForbidden:             "已登录但无权限（code 40301）",
	http.StatusNotFound:              "资源不存在（code 40401）",
	http.StatusConflict:              "唯一约束 / 乐观锁命中 0 行 / 状态不允许（code 40901）",
	http.StatusTooManyRequests:       "请求过于频繁（code 42901），同一个 IP 的登录尝试超过阈值",
	http.StatusRequestEntityTooLarge: "请求体过大（code 40001）",
	http.StatusInternalServerError:   "服务器内部错误（code 50001），真实原因只进日志",
	http.StatusGatewayTimeout:        "请求处理超时（code 50401）",
	http.StatusUnprocessableEntity:   "参数校验不通过（code 42201）",
}

// successResponseDescription 是成功响应在文档里的口径。
var successResponseDescription = "成功（code 0），响应体是 {code,message,data,request_id} 统一信封"

// humaErrResponse 为 operation 声明一条失败响应：文案取自码表口径，
// schema 由 installErrorSchema 补成 ErrorBody 的 $ref。
func humaErrResponse(status int) *huma.Response {
	desc := errorResponseDescriptions[status]
	return &huma.Response{
		Description: desc,
		Content: map[string]*huma.MediaType{
			"application/json": {},
		},
	}
}

// installErrorSchema 把所有失败响应的 schema 指向同一个 ErrorBody 组件。
//
// huma 内生错误（校验 422、绑定 400）与业务错误最终写出的都是
// {code,message,request_id}，但 operation 上声明的失败响应没有 schema——
// 不补的话文档里只有一句类型名，照着写的前端不知道失败体长什么样。
// 之所以注册完再补：huma.Register 时组件表才收齐，这里只需要覆盖一遍。
func installErrorSchema(spec *huma.OpenAPI) {
	if spec.Components == nil {
		spec.Components = &huma.Components{}
	}
	if spec.Components.Schemas == nil {
		spec.Components.Schemas = huma.NewMapRegistry("#/components/schemas/", huma.DefaultSchemaNamer)
	}

	// 直接挂 schema 而不是经 reflect：ErrorBody 是文档概念（真实类型
	// humaframe.envelopeError 未导出），手工写出来还能带上字段说明。
	spec.Components.Schemas.Map()[errorSchemaName] = &huma.Schema{
		Type: "object",
		Properties: map[string]*huma.Schema{
			"code":       {Type: "integer", Description: "业务码，非 0 表示失败"},
			"message":    {Type: "string", Description: "给人看的文案，可直接展示"},
			"request_id": {Type: "string", Description: "与响应头 X-Request-ID 一致"},
		},
		Required: []string{"code", "message"},
	}

	ref := &huma.Schema{Ref: "#/components/schemas/" + errorSchemaName}
	for _, item := range spec.Paths {
		if item == nil {
			continue
		}
		for _, op := range []*huma.Operation{item.Get, item.Post, item.Put, item.Delete, item.Head, item.Options} {
			if op == nil {
				continue
			}
			if op.Responses == nil {
				continue
			}
			for code, resp := range op.Responses {
				n, err := strconv.Atoi(code)
				if err != nil || n < http.StatusBadRequest || resp == nil {
					continue
				}
				for _, media := range resp.Content {
					media.Schema = ref
				}
			}
		}
	}
}

// routeIndex 记录「路径模板 → 允许的方法」，用来区分 404 与 405。
//
// 兜底处理器挂在 mux 的 "/" 上，只能知道「没有路由接住这次请求」，不知道是
// 路径不存在还是方法不对。模板取自 OpenAPI 文档，与路由注册同源；文档路由在
// 生产只是不暴露，路径集合本身照样完整。
type routeIndex map[string][]string

func newRouteIndex(humaPaths map[string]*huma.PathItem) routeIndex {
	idx := make(routeIndex)
	for path, item := range humaPaths {
		if item == nil {
			continue
		}
		for method, op := range map[string]*huma.Operation{
			http.MethodGet: item.Get, http.MethodPost: item.Post,
			http.MethodPut: item.Put, http.MethodDelete: item.Delete,
			http.MethodHead: item.Head, http.MethodOptions: item.Options,
		} {
			if op != nil {
				idx[path] = append(idx[path], method)
			}
		}
	}
	return idx
}

// match 返回该路径允许的方法；路径本身不存在时返回 nil。
func (idx routeIndex) match(path string) []string {
	var methods []string
	for tpl, ms := range idx {
		if matchPathTemplate(tpl, path) {
			methods = append(methods, ms...)
		}
	}
	slices.Sort(methods)
	return methods
}

// matchPathTemplate 按段比较路径模板，{name} 段匹配任意非空段。
func matchPathTemplate(tpl, path string) bool {
	tplSegs := strings.Split(strings.Trim(tpl, "/"), "/")
	pathSegs := strings.Split(strings.Trim(path, "/"), "/")
	if len(tplSegs) != len(pathSegs) {
		return false
	}
	for i, seg := range tplSegs {
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
			if pathSegs[i] == "" {
				return false
			}
			continue
		}
		if seg != pathSegs[i] {
			return false
		}
	}
	return true
}

// notFound 是兜底处理器：路径存在但方法不匹配时给 405，其余给 404。
//
// 两个响应都是 text/plain 且不带换行——这是改造前就有的形状（走兜底说明不是
// 业务接口，不该套信封），网关的规则可能按它匹配。405 额外带 Allow，客户端据此
// 能自己纠正，不必去翻文档。
func notFound(idx routeIndex) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if allow := idx.match(r.URL.Path); len(allow) > 0 {
			w.Header().Set("Allow", strings.Join(allow, ", "))
			w.Header().Set("Content-Type", "text/plain")
			w.WriteHeader(http.StatusMethodNotAllowed)
			_, _ = w.Write([]byte("405 method not allowed"))
			return
		}

		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("404 page not found"))
	}
}
