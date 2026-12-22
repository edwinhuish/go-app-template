// Command catalog 打印插件能力目录。
//
// 它是「后端侧的能力契约」在类型同步链路上的那一步：根目录的
// `task types:sync` 先跑它（目录本身不合法就当场失败），再让插件侧
// 按同一份目录生成类型。两边读的是同一份正本，因此不会漂移。
//
// 用法：
//
//	go run ./cmd/catalog          # 打印能力目录（JSON）
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"example.com/app/internal/pluginhost"
)

func main() {
	catalog, err := pluginhost.DefaultCatalog()
	if err != nil {
		fmt.Fprintf(os.Stderr, "✗ 能力目录不合法：%v\n", err)
		os.Exit(1)
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(map[string]any{
		"version": catalog.Version(),
		"paths":   catalog.Paths(),
	}); err != nil {
		fmt.Fprintf(os.Stderr, "✗ 输出能力目录：%v\n", err)
		os.Exit(1)
	}
}
