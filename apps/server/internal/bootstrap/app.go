// Package bootstrap 负责依赖装配：把配置、基础设施、仓储、服务、handler 串起来。
//
// 组装逻辑集中在这一处，好处是依赖关系一眼可见，也避免各处 New 满天飞。
// 将来依赖复杂度上升，可以平滑替换成 wire 生成。
package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"gorm.io/gorm"

	"example.com/app/internal/config"
	"example.com/app/internal/handler"
	"example.com/app/internal/infra/cache"
	"example.com/app/internal/infra/database"
	"example.com/app/internal/infra/logger"
	"example.com/app/internal/model"
	"example.com/app/internal/pluginhost"
	"example.com/app/internal/repository"
	"example.com/app/internal/server"
	"example.com/app/internal/server/middleware"
	"example.com/app/internal/service"
)

// 编译期钉住装配关系：NewAuthService 返回的具体类型要同时满足
// handler 的完整鉴权接口与 middleware 的最小校验接口。方法集变了，
// 这里第一个红，而不是等到请求打进来。authService 是未导出类型，
// 用 NewAuthService 的返回值表达式来断言。
var (
	_ handler.AuthService      = service.NewAuthService(nil, nil, service.AuthConfig{})
	_ middleware.TokenVerifier = service.NewAuthService(nil, nil, service.AuthConfig{})
)

// App 持有进程级资源，供 main 启动与优雅退出使用。
type App struct {
	Config *config.Config
	// Server 是 HTTP 层的成品（路由 + 中间件 + 文档），对外只给 Handler()。
	Server *server.Server
	DB     *gorm.DB
	Cache  cache.Cache
	// Tx 把一次跨仓储的写入收进同一个事务。仓储从 ctx 取连接，所以只要在最外层
	// 套一次 Transaction，里面所有仓储调用自动加入，不会漏掉某一条写。
	//
	// 示例服务都是单表写入，不需要它；它作为装配产物交出去，供接业务时使用。
	Tx  repository.TxManager
	Log *slog.Logger

	// Plugins 是插件宿主：卸载插件时要把 VM 与句柄成对释放。
	Plugins *pluginhost.Host

	// httpSrv 由 Run 创建、Stop 释放；New 不碰监听，装配与运行分离。
	httpSrv *http.Server
}

// models 是全部需要同步结构的模型。
//
// 集中声明一次：结构同步、将来的备份与迁移都读同一份清单，
// 分开写必然漏表——而漏表的表现是「第一次写入这张表时 no such table」。
var models = []any{
	&model.User{},
	&model.Note{},
}

// New 完成全部装配。任何一步失败都直接返回，避免带病启动。
//
// version 由 main 传入（构建期注入），只用于 OpenAPI 文档里的版本号。
func New(cfg *config.Config, version string) (*App, error) {
	log := logger.New(cfg.Log.Level, cfg.Log.Format)
	slog.SetDefault(log)

	db, err := database.Open(cfg.Database, log)
	if err != nil {
		return nil, err
	}

	if cfg.Database.AutoMigrate {
		if err := database.AutoMigrate(db, models...); err != nil {
			_ = database.Close(db)
			return nil, err
		}
		log.Info("数据库结构已同步")
	}

	c, err := cache.New(cfg.Cache, log)
	if err != nil {
		_ = database.Close(db)
		return nil, fmt.Errorf("初始化缓存: %w", err)
	}

	// ---- 数据访问层 ----
	userRepo := repository.NewUserRepository(db)
	noteRepo := repository.NewNoteRepository(db)
	// 跨仓储的写入走它：ctx 里带事务，仓储按 ctx 自动加入。
	// 示例服务是单表写入，用不到；接业务时把 txs 传给需要多处落库的服务。
	txs := repository.NewTxManager(db)

	// ---- 业务层 ----
	authSvc := service.NewAuthService(userRepo, c, service.AuthConfig{
		Secret:          cfg.JWT.Secret,
		Expire:          cfg.JWT.ExpireDuration(),
		MaxLoginFail:    cfg.JWT.MaxLoginFail,
		LoginFailWindow: cfg.JWT.LoginFailWindowDuration(),
	}, service.WithAuthLogger(log))

	noteSvc := service.NewNoteService(noteRepo, service.WithNoteLogger(log))
	userSvc := service.NewUserService(userRepo)

	// ---- 插件宿主 ----
	// 插件产物目录为空或不存在都不是错误：服务照常启动，插件路由回 404。
	plugins, err := pluginhost.New(pluginhost.Config{
		Dir:            cfg.Plugin.Dir,
		HotReload:      cfg.Plugin.HotReload,
		ReloadInterval: cfg.Plugin.ReloadInterval,
		Disabled:       cfg.Plugin.Disabled,
	}, log)
	if err != nil {
		_ = database.Close(db)
		return nil, fmt.Errorf("初始化插件宿主: %w", err)
	}

	// ---- HTTP 层 ----
	// 缓存同时交给 HTTP 层做限流计数：登录接口按 IP 分桶，计数与会话共享同一套存储，
	// 切 redis 之后多实例也共用一份。
	httpServer := server.New(cfg, log, authSvc, c, server.Handlers{Auth: handler.NewAuthHandler(authSvc),
		Note: handler.NewNoteHandler(noteSvc),
		User: handler.NewUserHandler(userSvc),
	}, version, plugins.Handler())

	app := &App{Config: cfg, Server: httpServer, DB: db, Cache: c, Tx: txs, Log: log, Plugins: plugins}

	// 种子数据放在装配最后：它要往各表写数据，依赖上面全部就位。
	if cfg.Database.Seed {
		if err := app.seed(context.Background(), userRepo, authSvc); err != nil {
			app.Close()
			return nil, fmt.Errorf("初始化种子数据: %w", err)
		}
	}

	return app, nil
}

// Close 释放进程级资源，按依赖倒序关闭。
func (a *App) Close() {
	if a.Plugins != nil {
		a.Plugins.Close()
	}
	if a.Cache != nil {
		if err := a.Cache.Close(); err != nil {
			a.Log.Warn("关闭缓存出错", "err", err)
		}
	}
	if a.DB != nil {
		if err := database.Close(a.DB); err != nil {
			a.Log.Warn("关闭数据库出错", "err", err)
		}
	}
}

// Run 启动 HTTP 服务并阻塞到收到退出信号，返回时服务已优雅关闭。
//
// 读/写/空闲超时是 http.Server 的连接级保护，与请求级上限（middleware.RequestTimeout）
// 各管一段：ReadTimeout 挡 slowloris，WriteTimeout 比请求超时多留一段，免得
// 30 秒的活儿刚好在写响应时被掐断，客户端拿到半截 JSON。
func (a *App) Run() error {
	a.httpSrv = &http.Server{
		Addr:    a.Config.HTTP.Addr,
		Handler: a.Server.Handler(),
		// 读请求头的上限：挡住 slowloris 那类「慢慢发头、一直占着连接」的客户端。
		ReadHeaderTimeout: 10 * time.Second,
		// 读整个请求（含 body）的上限。它挡的是「发得极慢」，不是「发得很大」——
		// 后者由 middleware.BodyLimit 管。
		ReadTimeout: 60 * time.Second,
		// 写完响应的时间上限：比单请求处理上限（30s）多留一段，
		// 免得 30 秒的活儿刚好在写响应时被掐断，客户端拿到半截 JSON。
		WriteTimeout: 35 * time.Second,
		// keep-alive 空闲连接的回收时间：浏览器复用连接，但不能永远留着。
		IdleTimeout: 120 * time.Second,
	}

	serveErr := make(chan error, 1)
	go func() {
		a.Log.Info("服务启动", "addr", a.Config.HTTP.Addr, "env", a.Config.App.Env, "cache", a.Cache.Driver())
		if err := a.httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	select {
	case err := <-serveErr:
		return fmt.Errorf("HTTP 服务异常退出: %w", err)
	case <-ctx.Done():
		a.Log.Info("收到退出信号，开始优雅关闭")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), a.Config.ShutdownDuration())
	defer cancel()

	if err := a.httpSrv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("优雅关闭超时: %w", err)
	}
	a.Log.Info("服务已退出")
	return nil
}
