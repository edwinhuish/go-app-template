// Package handler 是 HTTP 适配层。
//
// 只做三件事：解析参数、调用 service、返回统一响应体。
// 任何业务判断都不应出现在这里——它决定的是「怎么把 HTTP 翻译成一次服务调用」，
// 而不是「这件事该不该做」。
//
// P3/P4 迁移后：huma 路由（auth/notes）的解析与校验由 huma 按标签完成，
// 本文件只剩 Fuego 侧仍在用的辅助（validator、ensureJSONBody），
// P5 全量切换后随 Fuego 一起退场。
package handler

import (
	"errors"
	"fmt"
	"mime"
	"net/http"

	"github.com/go-playground/validator/v10"

	"example.com/app/internal/pkg/errs"
)

// validate 是全包唯一（也是交给 Fuego 的那一个）校验器实例。
//
// 标签名必须显式改成 binding：validator 默认读 validate，不改的话 dto 上的
// binding 约束会被静默忽略，校验看上去「通过了」。两个实例各配一次标签名的做法
// 更危险——配错一个就有一半接口不校验，所以这里只留一个，见 Validator。
var validate = newValidator()

func newValidator() *validator.Validate {
	v := validator.New()
	v.SetTagName("binding")
	return v
}

// Validator 把本包的校验器交给 Fuego 复用（在 server 装配时注入）。
//
// 必须是同一个实例：Fuego 的 c.Body() 用它校验请求体，bindQuery 用它校验查询参数，
// 文档的 schema 生成又读同一批 binding 标签——三者共用一个配置，才不会出现
// 「文档要求 1~128 字、实际只校验非空」这种漂移。
func Validator() *validator.Validate { return validate }

// ensureJSONBody 拒绝非 JSON 的请求体。
//
// Fuego 的 body() 按 Content-Type 选解码器：text/plain 分支走的是 `any(s).(B)`
// 类型断言，对结构体请求体会直接 panic；form / xml / yaml 各有自己的解析路径。
// 本服务对外只有 JSON，在这里提前拒掉，别把框架的分支暴露给调用方。
// （仅剩 users / healthz 等 Fuego 路由在用，P5 全量切换后随 Fuego 一起退场。）
func ensureJSONBody(r *http.Request) error {
	ct := r.Header.Get("Content-Type")
	if ct == "" {
		// 不写 Content-Type 时 Fuego 默认按 JSON 解析，与改造前一致。
		return nil
	}
	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil || mediaType != "application/json" {
		return errs.BadRequest("请求体必须是 application/json")
	}
	return nil
}

// validationMessage 把校验错误翻译成可定位的中文提示。
//
// 直接把 validator 的英文原句抛给用户，会出现「Key: 'X.Field' Error:Field
// validation for 'Field' failed on the 'required' tag」这类没人看得懂的内容。
func validationMessage(err error) string {
	var ve validator.ValidationErrors
	if errors.As(err, &ve) && len(ve) > 0 {
		fe := ve[0]
		field := fe.Field()
		switch fe.Tag() {
		case "required":
			return fmt.Sprintf("参数 %s 不能为空", field)
		case "email":
			return fmt.Sprintf("参数 %s 不是合法的邮箱", field)
		case "max":
			return fmt.Sprintf("参数 %s 长度不能超过 %s", field, fe.Param())
		case "min":
			return fmt.Sprintf("参数 %s 长度不能少于 %s", field, fe.Param())
		case "gte":
			return fmt.Sprintf("参数 %s 不能小于 %s", field, fe.Param())
		default:
			return fmt.Sprintf("参数 %s 校验失败(%s)", field, fe.Tag())
		}
	}
	return "请求参数格式不正确"
}
