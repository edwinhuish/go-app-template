// Command openapi 输出后端的 OpenAPI 文档。
//
// 它是「前端类型由后端契约生成」那一步的来源：根目录的 task types:sync 先跑它，
// 把文档写进前端目录，再由前端生成 src/api/schema.d.ts。
//
// 用法：
//
//	go run ./cmd/openapi                 # 打到标准输出
//	go run ./cmd/openapi -out spec.json  # 写文件
//
// 输出路径由调用方给：本命令不知道前端在哪，也不该知道。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"example.com/app/internal/bootstrap"
	"example.com/app/internal/config"
)

func main() {
	version := flag.String("version", "dev", "写进文档里的版本号")
	configDir := flag.String("config-dir", ".", "配置目录（只用应用名与文档开关）")
	out := flag.String("out", "", "输出文件；不给就打到标准输出")
	flag.Parse()

	// 文档里没有密钥，但配置校验要求 JWT_SECRET 非空（生产还要 32 位以上）。
	// 这里给一个占位值：它只用来通过校验，不参与签发令牌，也不会进文档。
	if os.Getenv("JWT_SECRET") == "" {
		_ = os.Setenv("JWT_SECRET", "openapi-spec-placeholder-not-a-real-secret")
	}

	cfg, err := config.Load(*configDir, "")
	if err != nil {
		fmt.Fprintf(os.Stderr, "✗ 读取配置：%v\n", err)
		os.Exit(1)
	}

	doc, err := json.MarshalIndent(bootstrap.OpenAPISpec(cfg, *version), "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "✗ 生成 OpenAPI 文档：%v\n", err)
		os.Exit(1)
	}
	doc = append(doc, '\n')

	if *out == "" {
		if _, err := os.Stdout.Write(doc); err != nil {
			fmt.Fprintf(os.Stderr, "✗ 输出 OpenAPI 文档：%v\n", err)
			os.Exit(1)
		}
		return
	}

	if err := os.WriteFile(*out, doc, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "✗ 写 OpenAPI 文档到 %s：%v\n", *out, err)
		os.Exit(1)
	}
	fmt.Printf("✓ OpenAPI 文档已写入 %s\n", *out)
}
