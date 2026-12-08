package humaframe

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"example.com/app/internal/ctxs"
)

// ridFrom 从 huma 的请求上下文取 request_id。中间件已把值放进 context 与
// 响应头（middleware.RequestID），这里只读 ctxs——不再定义第二个存储位置。
func ridFrom(hctx huma.Context) string {
	return ctxs.RequestID(hctx.Context())
}

// zhMessage 把 huma 的英文校验文案翻成中文。
//
// huma 校验失败时的 detailErrs 是 []*huma.ErrorDetail{Location, Message, Value}，
// Message 形如 "expected length >= 2"、"expected required property title to be
// present"、"invalid integer"。这些文案会直接进响应体的 message，给最终用户看，
// 所以按模板翻译；翻不出的（huma 版本升级新增的模板）退回默认文案而不是透英文。
func zhMessage(status int, msg string, detailErrs []error) string {
	if status != http.StatusUnprocessableEntity && status != http.StatusBadRequest {
		return ""
	}
	if len(detailErrs) == 0 {
		return ""
	}
	parts := make([]string, 0, len(detailErrs))
	for _, e := range detailErrs {
		d, ok := e.(*huma.ErrorDetail)
		if !ok {
			return ""
		}
		parts = append(parts, translateDetail(d))
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, "；")
}

var (
	reRequired  = regexp.MustCompile(`expected required property (\S+) to be present`)
	reMinLength = regexp.MustCompile(`expected length >= (\d+)`)
	reMaxLength = regexp.MustCompile(`expected length <= (\d+)`)
	reMin       = regexp.MustCompile(`expected number >= (\d+)`)
	reMax       = regexp.MustCompile(`expected number <= (\d+)`)
	reInvalid   = regexp.MustCompile(`invalid (integer|string|boolean|number|uuid|date-time)`)
	rePattern   = regexp.MustCompile(`expected string to match pattern format`)
	reEnum      = regexp.MustCompile(`expected value to be one of "(.+)"`)
)

// translateDetail 翻译单条错误明细；location 只保留首个段（body/title），
// 修饰成「字段名：原因」的人话。翻不出的模板返回空串，由上层退回默认文案。
func translateDetail(d *huma.ErrorDetail) string {
	field := d.Location
	if i := strings.Index(field, "."); i > 0 {
		field = field[:i]
	}
	// path/query 参数的 location 形如 "query.page"——首段就是来源，字段取第二段。
	if segs := strings.SplitN(d.Location, ".", 3); len(segs) >= 2 && (segs[0] == "path" || segs[0] == "query" || segs[0] == "header") {
		field = segs[1]
	}

	msg := d.Message
	switch {
	case msg == "expected string":
		return fmt.Sprintf("%s 格式不正确", field)
	case msg == "expected integer" || reInvalid.MatchString(msg):
		return fmt.Sprintf("%s 格式不正确", field)
	case reRequired.MatchString(msg):
		return fmt.Sprintf("%s 不能为空", reRequired.FindStringSubmatch(msg)[1])
	case reMinLength.MatchString(msg):
		return fmt.Sprintf("%s 长度不能少于 %s", field, reMinLength.FindStringSubmatch(msg)[1])
	case reMaxLength.MatchString(msg):
		return fmt.Sprintf("%s 长度不能超过 %s", field, reMaxLength.FindStringSubmatch(msg)[1])
	case reMin.MatchString(msg):
		return fmt.Sprintf("%s 不能小于 %s", field, reMin.FindStringSubmatch(msg)[1])
	case reMax.MatchString(msg):
		return fmt.Sprintf("%s 不能大于 %s", field, reMax.FindStringSubmatch(msg)[1])
	case rePattern.MatchString(msg):
		return fmt.Sprintf("%s 格式不正确", field)
	case reEnum.MatchString(msg):
		return fmt.Sprintf("%s 取值不合法", field)
	}
	return ""
}
