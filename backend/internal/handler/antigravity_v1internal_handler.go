package handler

import (
	"net/http"
	"strings"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
)

// AntigravityV1InternalActionParam 是 v1internal 路由的段内参数名。路由注册为
// "/v1internal:<param>"，gin 把冒号连同动作名一起放进参数值（":streamGenerateContent"）。
const AntigravityV1InternalActionParam = "v1internalAction"

// AntigravityV1Internal 接收 Antigravity 原生线格式（cloudcode-pa v1internal）的生成请求：
//
//	POST /v1internal:streamGenerateContent
//	POST /v1internal:generateContent
//	POST /v1internal:countTokens
//	{"model": "gemini-4-neon-high", "project": "...", "request": {<Gemini generateContent body>}, ...}
//
// 请求里客户端自带的 project / userAgent / requestType / requestId 不会透传：
// 网关只取 model 与 request，解包后交给 Gemini 原生（/v1beta）链路，由选中的
// Antigravity 账号按自身 project_id 与客户端指纹重新封装；调度、计费、failover、
// 思考档位变体解析都与 /antigravity/v1beta 一致。响应按 v1internal 线格式
// （{"response": ...}）写回。
func (h *GatewayHandler) AntigravityV1Internal(c *gin.Context) {
	action := strings.TrimPrefix(strings.TrimSpace(c.Param(AntigravityV1InternalActionParam)), ":")
	switch action {
	case "streamGenerateContent", "generateContent", "countTokens":
	default:
		googleError(c, http.StatusNotFound, "Unsupported v1internal method: "+action)
		return
	}

	body, err := pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
	if err != nil {
		reqLog := requestLogger(c, "handler.antigravity_v1internal")
		if handleRequestBodyReadError(c, reqLog, err) {
			return
		}
		status, message := requestBodyReadFailure(reqLog, c.Request, err)
		googleErrorWithType(c, status, "invalid_request_error", "", message)
		return
	}
	model, inner, message := parseAntigravityV1InternalRequest(body)
	if message != "" {
		googleError(c, http.StatusBadRequest, message)
		return
	}
	requestLogger(c, "handler.antigravity_v1internal").Debug("antigravity.v1internal.unwrapped",
		zap.String("model", model), zap.String("action", action))

	service.MarkAntigravityV1InternalWire(c)
	requestmodel.ResetRequestBody(c.Request, inner)
	setGinParam(c, "modelAction", "/"+model+":"+action)
	h.GeminiV1BetaModels(c)
}

// parseAntigravityV1InternalRequest 从 v1internal 请求体取出模型名与内层 Gemini 请求。
// countTokens 的模型可能只写在 request.model（"models/xxx"）里。
func parseAntigravityV1InternalRequest(body []byte) (model string, inner []byte, message string) {
	if len(body) == 0 {
		return "", nil, "Request body is empty"
	}
	if !gjson.ValidBytes(body) {
		return "", nil, "Invalid JSON payload"
	}
	request := gjson.GetBytes(body, "request")
	if !request.IsObject() {
		return "", nil, "Missing request object"
	}
	model = strings.TrimSpace(gjson.GetBytes(body, "model").String())
	if model == "" {
		model = strings.TrimSpace(request.Get("model").String())
	}
	model = strings.TrimPrefix(model, "models/")
	if model == "" {
		return "", nil, "Missing model"
	}
	if strings.ContainsAny(model, "/:?#") || !service.IsSafeGeminiModelPathSegment(model) {
		return "", nil, "Invalid model"
	}
	return model, []byte(request.Raw), ""
}

func setGinParam(c *gin.Context, key, value string) {
	for i := range c.Params {
		if c.Params[i].Key == key {
			c.Params[i].Value = value
			return
		}
	}
	c.Params = append(c.Params, gin.Param{Key: key, Value: value})
}
