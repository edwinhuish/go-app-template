package server

import (
	"log/slog"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"example.com/app/internal/config"
	"example.com/app/internal/server/humaframe"
)

// Spec 只构造 OpenAPI 文档：注册路由，但不监听端口、不连数据库、不建缓存。
//
// 用途是给前端生成类型——文档与路由注册同源，所以「后端改了接口、前端类型没跟上」
// 这种漂移不可能长期存在。前端那一步见 apps/web 的 types:sync 任务。
//
// auth 与 limiter 传 nil：它们只在请求真正到来时被调用，注册阶段用不到。
func Spec(cfg *config.Config, version string, h Handlers) *huma.OpenAPI {
	mux := http.NewServeMux()

	// 文档路由的开关与运行期一致：release / prod 下不暴露 /openapi 与 /docs。
	openapiPath, docsPath := "", ""
	if docsEnabled(cfg) {
		openapiPath, docsPath = "/openapi", "/docs"
	}
	humaAPI := humago.New(mux, humaframe.Config(cfg.App.Name+" API", version, openapiPath, docsPath))

	registerRoutes(humaAPI, slog.Default(), h, nil, nil)

	// 失败响应统一指向 ErrorBody 组件：与运行期写出的是同一个形状。
	installErrorSchema(humaAPI.OpenAPI())

	return humaAPI.OpenAPI()
}
