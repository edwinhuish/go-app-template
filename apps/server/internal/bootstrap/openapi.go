package bootstrap

import (
	"github.com/danielgtaylor/huma/v2"

	"example.com/app/internal/config"
	"example.com/app/internal/handler"
	"example.com/app/internal/server"
	"example.com/app/internal/service"
)

// OpenAPISpec 只装配文档需要的依赖：不连数据库、不建缓存、不监听端口。
//
// 服务层在这里用 nil 仓储构造：文档只关心「有哪些路由、参数与响应长什么样」，
// handler 一行都不会被执行，因此不需要真实的仓储与缓存。
//
// 用途是给前端生成类型（前端那一步见 apps/web 的 types:sync 任务）。
func OpenAPISpec(cfg *config.Config, version string) *huma.OpenAPI {
	authSvc := service.NewAuthService(nil, nil, service.AuthConfig{
		Secret:          cfg.JWT.Secret,
		Expire:          cfg.JWT.ExpireDuration(),
		MaxLoginFail:    cfg.JWT.MaxLoginFail,
		LoginFailWindow: cfg.JWT.LoginFailWindowDuration(),
	})
	noteSvc := service.NewNoteService(nil)
	userSvc := service.NewUserService(nil)

	return server.Spec(cfg, version, server.Handlers{
		Auth: handler.NewAuthHandler(authSvc),
		Note: handler.NewNoteHandler(noteSvc),
		User: handler.NewUserHandler(userSvc),
	})
}
