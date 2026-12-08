// Package server 负责组装 Fuego 引擎、路由表与中间件链。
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
	"github.com/getkin/kin-openapi/openapi3"
	"github.com/go-fuego/fuego"

	"example.com/app/internal/config"
	"example.com/app/internal/handler"
	"example.com/app/internal/pkg/response"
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
)

// Server 是 HTTP 层的成品：路由已注册、中间件已串好，对外只暴露 Handler()。
//
// 刻意不把 *fuego.Server 传出去：能拿到它就等于能绕过这里再注册一条路由，
// 而那条路由不会有 OpenAPI 描述——「完全 code-first」的那点保证就破了。
type Server struct {
	fg      *fuego.Server
	handler http.Handler
}

// Handler 返回可直接交给 http.Server 的处理器。
func (s *Server) Handler() http.Handler { return s.handler }

// New 构建整套 HTTP 层。
//
// version 只用于文档里的版本号，与二进制自己的 -version 同源。
func New(
	cfg *config.Config, log *slog.Logger, auth middleware.TokenVerifier,
	limiter middleware.Limiter, h Handlers, version string,
) *Server {
	fg := newFuegoServer(cfg, log, version)

	// huma 侧 API 与 Fuego 共用同一个 mux：Go 1.22 的 ServeMux 按「方法 + 路径」
	// 注册模式，两套路由互不踩脚。迁移期间（P3–P5）已切换的组在 huma 注册、
	// 其余仍在 Fuego；文档路由暂由 Fuego 独家提供（huma 的 OpenAPIPath/DocsPath
	// 置空，P5 启用），spec 里暂时缺 huma 这几条路径，405 兜底由 ServeMux 自己
	// 接（路径已注册但方法不对时自动 405 + Allow），不依赖 spec。
	humaframe.InstallErrorMapping()
	humaAPI := humago.New(fg.Mux, humaframe.Config(cfg.App.Name+" API", version, "", ""))

	registerRoutes(fg, humaAPI, log, h, auth, limiter)

	// 文档路由最后注册：它自己也是两条路由，先注册会让它们排在业务路由之前，
	// 出问题时不容易判断「文档是不是把业务路由盖住了」。
	fg.RegisterOpenAPIRoutes(fg)

	// 注册完才有完整的路径表，两处文档修补都只能在这里做：
	// 失败响应换成 {code,message,request_id}，成功响应换成 {code,message,data,request_id}。
	spec := fg.OpenAPI.Description()
	sanitizeErrorResponses(spec)
	envelopeSuccessResponses(spec)

	// 兜底处理器直接挂在 mux 上，不走 Fuego：它是基础设施而不是业务接口，
	// 不该出现在文档里，也不该占用一个 operation。注册顺序放在最后，是为了
	// 让它能看到全部已注册的路径——区分 404 与 405 要靠这份路径集合。
	// huma 侧已注册的路由不在 Fuego spec 里，把它们的「路径 → 方法」并进来：
	// auth 组切走后 GET /api/v1/auth/login 仍必须是 405 + Allow: POST。
	fg.Mux.Handle("/", notFound(newRouteIndex(spec, humaAPI.OpenAPI().Paths)))

	return &Server{
		fg: fg,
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
		)(fg.Mux),
	}
}

// newFuegoServer 装配 Fuego。
func newFuegoServer(cfg *config.Config, log *slog.Logger, version string) *fuego.Server {
	return fuego.NewServer(
		// 关掉 Fuego 自带的访问日志：它会把每个请求再打一行，与 AccessLog 重复。
		// 注意不要用 fuego.WithoutLogger()——它会把 slog 的默认 handler 换成 io.Discard，
		// 连带把我们自己的日志一起静音。
		fuego.WithLoggingMiddleware(fuego.LoggingConfig{
			DisableRequest:  true,
			DisableResponse: true,
		}),
		// 拒绝未知字段会让 {"title":"x","extra":1} 变成 400，与改造前不一致。
		// 这条在 c.Body() 里生效（readBody 走的就是它）。
		fuego.WithDisallowUnknownFields(false),
		// 把本项目的 validator 交给框架：它读 binding 标签，与文档生成、bindQuery
		// 共用同一个实例。换成第二个实例就等于给「校验是否生效」留了个开关。
		fuego.WithValidator(handler.Validator()),
		// 请求体上限：与 middleware.BodyLimit 用同一个值，而不是写 0。
		// Fuego 把 0 解释成「不限制」（body() 里 only if MaxBodySize != 0 才包
		// MaxBytesReader），而 HTTP 层真实生效的是 BodyLimit。两处写同一个数，
		// 将来谁改成 c.Body() 都不会出现「框架不限制、中间件限制」的隐性差异。
		fuego.WithMaxBodySize(bodyLimitBytes),
		fuego.WithSerializer(serialize),
		fuego.WithErrorSerializer(errorSerializer(log)),
		// 所有已注册路由的响应对外只有 JSON 一种格式，包括带显式状态码的那几条。
		// 挂成路由级而不是全局：404 兜底与 CORS 预检各有自己的 Content-Type。
		fuego.WithRouteOptions(fuego.OptionMiddleware(middleware.ContentTypeJSON())),
		fuego.WithSecurity(openapi3.SecuritySchemes{
			securitySchemeBearer: &openapi3.SecuritySchemeRef{
				Value: openapi3.NewSecurityScheme().
					WithType("http").
					WithScheme("bearer").
					WithBearerFormat("JWT"),
			},
		}),
		fuego.WithEngineOptions(
			// 去掉 Fuego 自动加的 X-Powered-By / Server-Timing / Trailer 三个响应头：
			// 改造前的响应里没有它们，凭空多出来会让网关与客户端的白名单对不上。
			fuego.WithoutFlowHeaders(),
			// 错误归类交给 errorHandler（见 error_handler.go）：框架抛出的带状态码
			// 错误会被翻成业务错误，而不是在序列化器里折成 500。信封的形状仍由
			// pkg/response 决定，不会被折成 Fuego 自己的 {title,status,detail}。
			fuego.WithErrorHandler(errorHandler),
			// 只承认 JSON。框架默认把 application/xml 也写进文档，而本服务根本没有 XML 分支；
			// 请求体那边的默认值是 */*，同样会让文档看起来「收什么都行」。
			fuego.WithRequestContentType("application/json"),
			fuego.WithResponseContentType("application/json"),
			// 让 binding 标签进入 schema，否则文档里的字段没有任何长度约束。
			fuego.WithOpenAPIGeneratorSchemaCustomizer(bindingSchemaCustomizer),
			fuego.WithOpenAPIConfig(openapiConfig(cfg, version)),
		),
	)
}

// openapiConfig 是文档相关的配置。
func openapiConfig(cfg *config.Config, version string) fuego.OpenAPIConfig {
	return fuego.OpenAPIConfig{
		Info: &openapi3.Info{
			Title:       cfg.App.Name + " API",
			Version:     version,
			Description: "由后端代码生成，与路由注册同源；业务码表见各接口的错误响应说明。",
		},
		SpecURL:    "/openapi.json",
		SwaggerURL: "/docs",
		// 不落盘：启动时顺手写一个 doc/openapi.json 会让工作区凭空多出文件。
		// 需要静态产物时从运行中的服务导出即可。
		DisableLocalSave: true,
		// 生产不暴露文档路由：改造前没有这些路由，保持生产对外接口集合不变。
		Disabled: !docsEnabled(cfg),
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
	s *fuego.Server, api huma.API, log *slog.Logger, h Handlers,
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

	// 管理端：先校验令牌、再校验角色，所以 Auth 写在 Chain 的前面（外层）。
	adminOnly := slices.Concat(
		[]fuego.RouteOption{
			fuego.OptionMiddleware(
				middleware.Chain(middleware.Auth(auth), middleware.RequireAdmin())),
			fuego.OptionSecurity(openapi3.SecurityRequirement{securitySchemeBearer: {}}),
		},
		errorResponses(http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden,
			http.StatusInternalServerError, http.StatusGatewayTimeout),
	)

	fuego.Get(s, "/healthz", handler.Health,
		doc("health", "存活检查", "system")...,
	)

	// —— auth / notes 组已切 huma（P3/P4）——
	//
	// 文档侧：security 声明与失败码逐条写在 operation 上，语义与 Fuego 时代的
	// secured / errorResponses 完全一致；响应体统一是 humaframe.Envelope，
	// schema 由 Register 的输出约束生成，不再需要「事后补 schema」。
	humaSecurity := []map[string][]string{{securitySchemeBearer: {}}}
	humaAuthMW := huma.Middlewares{humaMW(middleware.Auth(auth))}

	// 登录是唯一一个「未登录也能触发 CPU 密集操作」的接口，单独按 IP 限流：
	// 按用户名锁定拦得住「猜同一个账号」，拦不住「换着用户名刷」。
	loginGuardHuma := huma.Middlewares{
		humaMW(middleware.RateLimit(log, limiter, "login", loginRateLimit, loginRateWindow)),
	}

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

	// —— notes 组已切 huma（P4）——
	//
	// 与 auth 组同一套约定：security + 失败码逐条声明；422（huma 校验默认）
	// 是新契约，取代 Fuego 时代的 400/40001。
	noteErr := func(codes ...int) map[string]*huma.Response {
		res := map[string]*huma.Response{
			"200": {Description: successResponseDescription},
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
		Responses:     noteErr(http.StatusConflict),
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

	fuego.Get(s, "/api/v1/users", h.User.List,
		slices.Concat(doc("listUsers", "账号目录（仅管理员）", "user"), adminOnly)...,
	)
}

// doc 是一条路由的通用文档选项。
func doc(operationID, summary, tag string) []fuego.RouteOption {
	return []fuego.RouteOption{
		fuego.OptionOperationID(operationID),
		fuego.OptionTags(tag),
		fuego.OptionSummary(summary),
	}
}

// errorResponses 为指定的状态码声明失败响应。
//
// 用 OptionAddResponse 而不是 OptionAddError：后者已被标记弃用，
// 且它走的是「已存在就不覆盖」的路径，400/500 会被框架的默认值占住。
func errorResponses(codes ...int) []fuego.RouteOption {
	opts := make([]fuego.RouteOption, 0, len(codes))
	for _, code := range codes {
		opts = append(opts, fuego.OptionAddResponse(
			code,
			errorResponseDescriptions[code],
			fuego.Response{
				Type:         response.ErrorBody{},
				ContentTypes: []string{"application/json"},
			},
		))
	}
	return opts
}

// errorSchemaName 是失败响应共用的 schema 组件名。
const errorSchemaName = "ErrorBody"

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
}

// sanitizeErrorResponses 把文档里所有失败响应的模型换成统一信封。
//
// Fuego 默认给 400 与 500 挂的是它自己的 {title,status,detail}，而本服务实际返回
// {code,message,request_id}。不改的话文档比没有文档更误导人——照着写的前端会读错字段。
func sanitizeErrorResponses(spec *openapi3.T) {
	if spec == nil || spec.Components == nil {
		return
	}
	if spec.Components.Schemas == nil {
		spec.Components.Schemas = openapi3.Schemas{}
	}

	// 无条件覆盖：OptionAddResponse 已经从 response.ErrorBody 生成过一份同名 schema，
	// 但那份没有字段说明；留着它等于把文档里最需要解释的两个字段写成一串类型名。
	spec.Components.Schemas[errorSchemaName] = &openapi3.SchemaRef{Value: openapi3.NewObjectSchema().
		WithProperty("code", described(openapi3.NewIntegerSchema(), "业务码，非 0 表示失败")).
		WithProperty("message", described(openapi3.NewStringSchema(), "给人看的文案，可直接展示")).
		WithProperty("request_id", described(openapi3.NewStringSchema(), "与响应头 X-Request-ID 一致")).
		WithRequired([]string{"code", "message"})}

	// 用 $ref 而不是内联：43 处失败响应各写一份，等于把同一个结构复制 43 遍，
	// 改一处字段就得改 43 处，而漏改的表现是文档里两种错误形状并存。
	content := openapi3.NewContentWithSchemaRef(
		&openapi3.SchemaRef{Ref: "#/components/schemas/" + errorSchemaName},
		[]string{"application/json"},
	)

	for _, item := range spec.Paths.Map() {
		if item == nil {
			continue
		}
		for _, op := range item.Operations() {
			if op.Responses == nil {
				continue
			}
			for code, resp := range op.Responses.Map() {
				status, err := strconv.Atoi(code)
				if err != nil || status < http.StatusBadRequest || resp == nil || resp.Value == nil {
					continue
				}
				if desc, ok := errorResponseDescriptions[status]; ok {
					resp.Value.Description = &desc
				}
				resp.Value.Content = content
			}
		}
	}
}

// routeIndex 记录「路径模板 → 允许的方法」，用来区分 404 与 405。
//
// 兜底处理器挂在 mux 的 "/" 上，只能知道「没有路由接住这次请求」，不知道是
// 路径不存在还是方法不对。模板取自 OpenAPI 文档，与路由注册同源；文档路由在
// 生产只是不暴露，路径集合本身照样完整。迁移期间（P3–P5）路由分属两个框架，
// 所以两个 spec 都要并进来，漏一个就会把「方法不对」错报成「地址不存在」。
type routeIndex map[string][]string

func newRouteIndex(fuegoSpec *openapi3.T, humaPaths map[string]*huma.PathItem) routeIndex {
	idx := make(routeIndex)
	if fuegoSpec != nil {
		for path, item := range fuegoSpec.Paths.Map() {
			if item == nil {
				continue
			}
			for method := range item.Operations() {
				// 文档里的方法键是小写（get/post），Allow 头按约定写成大写。
				idx[path] = append(idx[path], strings.ToUpper(method))
			}
		}
	}
	for path, item := range humaPaths {
		if item == nil || item.Get == nil && item.Post == nil && item.Put == nil &&
			item.Delete == nil && item.Head == nil && item.Options == nil {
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

// described 设置 schema 的描述。kin-openapi 没有 WithDescription，
// 而字段说明对读文档的人是主要信息量，所以这里补一个短小的构造函数式辅助。
func described(s *openapi3.Schema, desc string) *openapi3.Schema {
	s.Description = desc
	return s
}

// successResponseDescription 是 huma 路由成功响应在文档里的口径，
// 与 Fuego 侧 envelopeSuccessResponses 补出来的口径一致。
var successResponseDescription = "成功（code 0），响应体是 {code,message,data,request_id} 统一信封"

// humaErrResponse 为 huma operation 声明一条失败响应：文案取自码表口径，
// 内容类型固定 JSON。schema 在 P5 启用 huma 文档路由时才真正暴露给消费方，
// 这里先与 Fuego 侧 errorResponses 保持同一份文案来源。
func humaErrResponse(status int) *huma.Response {
	desc := errorResponseDescriptions[status]
	return &huma.Response{
		Description: desc,
		Content: map[string]*huma.MediaType{
			"application/json": {},
		},
	}
}
