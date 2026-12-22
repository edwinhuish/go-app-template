package humaframe_test

// humaframe 的测试钉住三条「漏一条就是对外事故」的约定：
//
// 1. 错误映射：huma 内生错误（422/404/413/415/超时）必须翻成本项目的
//    业务码信封，且文案是中文——英文 title 透出去等于把框架内部实现暴露给消费方。
// 2. 中文校验文案：Huma 的 ErrorDetail 模板升级后可能翻不出（返回空退默认文案
//    是安全的，但把英文透出去不安全），这里把已知模板逐个钉住。
// 3. handler 错误出口：*errs.Error 必须保持业务码与文案，不被折成 500。
//
// 用真路由 + httptest 走完整管道（解析 → 校验 → handler → 序列化），
// 因为映射逻辑分散在 NewErrorWithContext 覆写、transformer 与 wrap 三处，
// 单测任何一处都不能证明「响应确实长这样」。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"example.com/app/internal/ctxs"
	"example.com/app/internal/pkg/errs"
	"example.com/app/internal/server/humaframe"
)

// newTestAPI 建一个最小可用的 huma API：装错误映射（生产在装配时调一次），
// 注入固定 request_id，关闭文档路由（与 release 行为一致）。
func newTestAPI(t *testing.T) *http.ServeMux {
	t.Helper()
	humaframe.InstallErrorMapping()

	cfg := humaframe.Config("test", "0", "", "")
	mux := http.NewServeMux()
	api := humago.New(mux, cfg)

	// 请求体必须挂在名为 Body 的字段上：huma 只对 Input.Body 生成 requestBody
	// 并做 schema 校验，字段平铺在 Input 上等于没有请求体（200 直通）。
	type in struct {
		Body struct {
			// 对应 required:"true" + minLength:"2"：缺字段或空串都拒绝。
			Title string `json:"title" minLength:"2" required:"true"`
		}
	}
	type out struct {
		Body *humaframe.Envelope[map[string]string]
	}
	humaframe.Register(api, huma.Operation{
		OperationID: "create", Method: http.MethodPost, Path: "/things",
	}, func(context.Context, *in) (*out, error) {
		return &out{Body: humaframe.OK(map[string]string{"id": "1"})}, nil
	})

	// 415 用例的操作：显式 Content-Type 只声明 text/plain，JSON 体打不到它，
	// huma 以 415 拒绝（unmarshaler 找不到对应 format）。
	humaframe.Register(api, huma.Operation{
		OperationID: "textonly", Method: http.MethodPost, Path: "/textonly",
		RequestBody: &huma.RequestBody{Content: map[string]*huma.MediaType{
			"text/plain": {},
		}},
	}, func(context.Context, *in) (*out, error) {
		return &out{Body: humaframe.OK(map[string]string(nil))}, nil
	})

	humaframe.Register(api, huma.Operation{
		OperationID: "get", Method: http.MethodGet, Path: "/things/{id}",
	}, func(context.Context, *struct {
		ID int `path:"id"`
	}) (*out, error) {
		return nil, errs.ErrNotFound
	})

	humaframe.Register(api, huma.Operation{
		OperationID: "slow", Method: http.MethodPost, Path: "/slow",
	}, func(context.Context, *in) (*out, error) {
		// 模拟业务层包了一层的真实超时：errors.Is 靠 %w 穿透，
		// 字符串拼接（errors.New("...: context deadline exceeded")）判不出。
		return nil, fmt.Errorf("slow handler: %w", context.DeadlineExceeded)
	})

	// 包一层 request_id：模拟 middleware.RequestID 把值放进 context。
	// 生产里它以 net/http 中间件形式存在，humago 适配器外层同样能裹。
	return mux
}

func do(mux *http.ServeMux, method, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req = req.WithContext(ctxs.WithRequestID(req.Context(), "rid-test"))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w
}

// envelopeOf 解析失败响应的最小字段（不引 json 反射断言库，手工取）。
type envelopeOf struct {
	Code      int    `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
	Data      any    `json:"data"`
}

func decode(t *testing.T, body string) envelopeOf {
	t.Helper()
	var e envelopeOf
	if err := jsonUnmarshal([]byte(body), &e); err != nil {
		t.Fatalf("响应不是合法 JSON：%v\n%s", err, body)
	}
	return e
}

// TestSuccessEnvelope 成功信封的形状与 request_id 注入（transformer 路径）。
func TestSuccessEnvelope(t *testing.T) {
	mux := newTestAPI(t)
	w := do(mux, http.MethodPost, "/things", `{"title":"hi"}`)

	if w.Code != http.StatusOK {
		t.Fatalf("状态码 = %d，期望 200", w.Code)
	}
	e := decode(t, w.Body.String())
	if e.Code != 0 || e.Message != "ok" {
		t.Fatalf("信封 = %+v，期望 code=0 message=ok", e)
	}
	if e.RequestID != "rid-test" {
		t.Fatalf("request_id = %q，期望 rid-test（transformer 注入失败）", e.RequestID)
	}
	if e.Data == nil {
		t.Error("data 被省略了：空切片约定要求 data 字段始终存在")
	}
}

// TestValidationErrorChinese 校验失败 → 422/42201 + 中文文案。
func TestValidationErrorChinese(t *testing.T) {
	mux := newTestAPI(t)
	w := do(mux, http.MethodPost, "/things", `{"title":""}`)

	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("状态码 = %d，期望 422", w.Code)
	}
	e := decode(t, w.Body.String())
	if e.Code != 42201 {
		t.Fatalf("code = %d，期望 42201", e.Code)
	}
	if e.RequestID != "rid-test" {
		t.Fatalf("request_id = %q，期望 rid-test", e.RequestID)
	}
	if e.Message == "" || hasASCIIOnlyWord(e.Message) {
		t.Errorf("校验文案不是中文：%q（huma 英文模板漏翻了）", e.Message)
	}
}

// TestBusinessErrorPassthrough errs.ErrNotFound 保持 404/40401 与默认文案。
func TestBusinessErrorPassthrough(t *testing.T) {
	mux := newTestAPI(t)
	// path 参数 abc 非法会被 huma 校验拦下（422），用合法 id 走业务错误路径。
	w := do(mux, http.MethodGet, "/things/7", "")

	if w.Code != http.StatusNotFound {
		t.Fatalf("状态码 = %d，期望 404", w.Code)
	}
	e := decode(t, w.Body.String())
	if e.Code != 40401 {
		t.Fatalf("code = %d，期望 40401", e.Code)
	}
	if e.Message != errs.ErrNotFound.Msg {
		t.Errorf("文案 = %q，期望 %q", e.Message, errs.ErrNotFound.Msg)
	}
}

// TestTimeoutMapped504 普通 error 被 huma 折 500 后，DeadlineExceeded 应被
// 识别并改写为 504/50401——与 response.Fail 的超时语义一致。
func TestTimeoutMapped504(t *testing.T) {
	mux := newTestAPI(t)
	w := do(mux, http.MethodPost, "/slow", `{"title":"hi"}`)

	if w.Code != http.StatusGatewayTimeout {
		t.Fatalf("状态码 = %d，期望 504", w.Code)
	}
	e := decode(t, w.Body.String())
	if e.Code != 50401 {
		t.Fatalf("code = %d，期望 50401", e.Code)
	}
	if e.Message != errs.ErrTimeout.Msg {
		t.Errorf("文案 = %q，期望 %q", e.Message, errs.ErrTimeout.Msg)
	}
}

// TestUnsupportedMediaTypeKept400 非 JSON Content-Type 保持 400/40001（决策 B）。
// 操作只声明 text/plain，发 JSON 体 → huma 415 → 覆写点改写成 400。
func TestUnsupportedMediaTypeKept400(t *testing.T) {
	mux := newTestAPI(t)
	req := httptest.NewRequest(http.MethodPost, "/textonly", strings.NewReader("hello"))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(ctxs.WithRequestID(req.Context(), "rid-test"))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("状态码 = %d，期望 400（415 应被改写）", w.Code)
	}
	if got := decode(t, w.Body.String()).Code; got != 40001 {
		t.Fatalf("code = %d，期望 40001", got)
	}
}

// hasASCIIOnlyWord 粗判文案里是否还有「整段的英文短语」（expected/invalid 等
// huma 模板词）。中文字段名会混入 ASCII（title），所以不能一刀切判无 ASCII。
func hasASCIIOnlyWord(msg string) bool {
	for _, w := range []string{"expected", "invalid", "property", "must be"} {
		if strings.Contains(msg, w) {
			return true
		}
	}
	return false
}

// jsonUnmarshal 独立小包装：避免每个用例都 import encoding/json。
func jsonUnmarshal(b []byte, v any) error {
	return json.Unmarshal(b, v)
}
