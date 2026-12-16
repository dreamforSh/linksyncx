package service

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

type antigravityStreamResult struct {
	usage            *ClaudeUsage
	firstTokenMs     *int
	clientDisconnect bool // 客户端是否在流式传输过程中断开
	usageIncomplete  bool
}

func (s *AntigravityGatewayService) observeAntigravityGeminiSSELine(c *gin.Context, line string) {
	observer := upstreamResponseModelObserverFromContext(c)
	if observer == nil {
		observer = beginUpstreamResponseModelObservation(c)
	}
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "data:") {
		return
	}
	payload := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
	if payload == "" || payload == "[DONE]" {
		return
	}
	// Observe the original payload: ObserveGemini supports both the v1internal
	// wrapper and direct Gemini response shapes. The main stream handler will
	// unwrap the same line for business processing, so unwrapping here would be
	// duplicate work on every SSE event.
	observer.ObserveGemini([]byte(payload))
}

// antigravityClientWriter 封装流式响应的客户端写入，自动检测断开并标记。
// 断开后所有写入操作变为 no-op，调用方通过 Disconnected() 判断是否继续 drain 上游。
type antigravityClientWriter struct {
	w                   gin.ResponseWriter
	flusher             http.Flusher
	rc                  *http.ResponseController
	deadlineUnsupported bool
	disconnected        bool
	prefix              string // 日志前缀，标识来源方法
	beforeFirstWrite    func()
	writeTimeout        time.Duration
	onDisconnect        func()
}

var (
	sseDataPrefixBytes = []byte("data: ")
	sseDoubleLFBytes   = []byte("\n\n")
	sseSingleLFBytes   = []byte("\n")
)

func newAntigravityClientWriter(w gin.ResponseWriter, flusher http.Flusher, prefix string) *antigravityClientWriter {
	var rc *http.ResponseController
	if w != nil {
		rc = http.NewResponseController(w)
	}
	return &antigravityClientWriter{
		w:            w,
		flusher:      flusher,
		rc:           rc,
		prefix:       prefix,
		writeTimeout: defaultAntigravityWriteTimeout,
	}
}

func (cw *antigravityClientWriter) armWriteDeadline() bool {
	if cw.writeTimeout <= 0 || cw.rc == nil || cw.deadlineUnsupported {
		return true
	}
	if err := cw.rc.SetWriteDeadline(time.Now().Add(cw.writeTimeout)); err != nil {
		if errors.Is(err, http.ErrNotSupported) {
			cw.deadlineUnsupported = true
			return true
		}
		cw.markDisconnected()
		return false
	}
	return true
}

func (cw *antigravityClientWriter) clearWriteDeadline() {
	if cw.writeTimeout > 0 && cw.rc != nil && !cw.deadlineUnsupported {
		_ = cw.rc.SetWriteDeadline(time.Time{})
	}
}

func (cw *antigravityClientWriter) flush() bool {
	if cw.flusher == nil {
		return true
	}
	if flusher, ok := cw.flusher.(interface{ FlushError() error }); ok {
		if err := flusher.FlushError(); err != nil {
			cw.markDisconnected()
			return false
		}
		return true
	}
	cw.flusher.Flush()
	return true
}

// Write 写入数据到客户端，写入失败时标记断开并返回 false
func (cw *antigravityClientWriter) Write(p []byte) bool {
	if cw.disconnected {
		return false
	}
	cw.prepareFirstWrite()
	if !cw.armWriteDeadline() {
		return false
	}
	n, err := cw.w.Write(p)
	if err != nil || n != len(p) {
		cw.clearWriteDeadline()
		cw.markDisconnected()
		return false
	}
	flushed := cw.flush()
	cw.clearWriteDeadline()
	return flushed
}

// WriteSSEData 零拷贝拼接写出 "data: <payload>\n\n"，避免每个 SSE chunk 经 fmt.Appendf 重新分配整块切片。
func (cw *antigravityClientWriter) WriteSSEData(payload []byte) bool {
	if cw.disconnected {
		return false
	}
	cw.prepareFirstWrite()
	if !cw.armWriteDeadline() {
		return false
	}
	ok := cw.writeRaw(sseDataPrefixBytes) && cw.writeRaw(payload) && cw.writeRaw(sseDoubleLFBytes)
	if !ok {
		cw.clearWriteDeadline()
		cw.markDisconnected()
		return false
	}
	flushed := cw.flush()
	cw.clearWriteDeadline()
	return flushed
}

// WriteLine 零格式解析写出 "<line>\n"。
func (cw *antigravityClientWriter) WriteLine(line string) bool {
	if cw.disconnected {
		return false
	}
	cw.prepareFirstWrite()
	if !cw.armWriteDeadline() {
		return false
	}
	n, err := cw.w.WriteString(line)
	ok := err == nil && n == len(line) && cw.writeRaw(sseSingleLFBytes)
	if !ok {
		cw.clearWriteDeadline()
		cw.markDisconnected()
		return false
	}
	flushed := cw.flush()
	cw.clearWriteDeadline()
	return flushed
}

func (cw *antigravityClientWriter) writeRaw(p []byte) bool {
	n, err := cw.w.Write(p)
	return err == nil && n == len(p)
}

func (cw *antigravityClientWriter) Fprintf(format string, args ...any) bool {
	if cw.disconnected {
		return false
	}
	return cw.Write(fmt.Appendf(nil, format, args...))
}

func (cw *antigravityClientWriter) Disconnected() bool { return cw.disconnected }

func (cw *antigravityClientWriter) prepareFirstWrite() {
	if cw.beforeFirstWrite == nil {
		return
	}
	prepare := cw.beforeFirstWrite
	cw.beforeFirstWrite = nil
	prepare()
}

func (cw *antigravityClientWriter) markDisconnected() {
	if cw.disconnected {
		return
	}
	cw.disconnected = true
	if cw.onDisconnect != nil {
		cw.onDisconnect()
	}
	logger.LegacyPrintf("service.antigravity_gateway", "Client disconnected during streaming (%s), continuing to drain upstream for billing", cw.prefix)
}

// handleStreamReadError 处理上游读取错误的通用逻辑。
// 返回 (clientDisconnect, handled)：handled=true 表示错误已处理，调用方应返回已收集的 usage。
func handleStreamReadError(err error, clientDisconnected bool, prefix string) (disconnect bool, handled bool) {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		logger.LegacyPrintf("service.antigravity_gateway", "Context canceled during streaming (%s), returning collected usage", prefix)
		return true, true
	}
	if clientDisconnected {
		logger.LegacyPrintf("service.antigravity_gateway", "Upstream read error after client disconnect (%s): %v, returning collected usage", prefix, err)
		return true, true
	}
	return false, false
}

// handleGeminiStreamToNonStreaming 读取上游流式响应，合并为非流式响应返回给客户端
// Gemini 流式响应是增量的，需要累积所有 chunk 的内容
func (s *AntigravityGatewayService) handleGeminiStreamToNonStreaming(c *gin.Context, resp *http.Response, startTime time.Time) (*antigravityStreamResult, error) {
	finalResponse, result, err := s.collectAntigravityStreamResponse(c, resp, startTime)
	if err != nil {
		return result, err
	}
	respBody, err := json.Marshal(finalResponse)
	if err != nil {
		result.usageIncomplete = true
		return result, fmt.Errorf("failed to marshal response: %w", err)
	}
	c.Data(http.StatusOK, "application/json", respBody)
	return result, nil
}

// getOrCreateGeminiParts copies the response paths it updates, leaving shared
// candidates/content maps and the caller's parts slice unchanged.
func getOrCreateGeminiParts(response map[string]any) (result map[string]any, existingParts []any, setParts func([]any)) {
	result = make(map[string]any, len(response)+1)
	for key, value := range response {
		result[key] = value
	}
	originalCandidates, _ := response["candidates"].([]any)
	candidates := append([]any(nil), originalCandidates...)
	if len(candidates) == 0 {
		candidates = make([]any, 1)
	}
	originalCandidate, _ := candidates[0].(map[string]any)
	candidate := make(map[string]any, len(originalCandidate)+1)
	for key, value := range originalCandidate {
		candidate[key] = value
	}
	candidates[0] = candidate
	originalContent, _ := candidate["content"].(map[string]any)
	content := make(map[string]any, len(originalContent)+1)
	for key, value := range originalContent {
		content[key] = value
	}
	if originalContent == nil {
		content["role"] = "model"
	}
	candidate["content"] = content
	parts, _ := content["parts"].([]any)
	existingParts = append([]any(nil), parts...)
	setParts = func(parts []any) {
		content["parts"] = parts
		result["candidates"] = candidates
	}
	return result, existingParts, setParts
}

// mergeCollectedPartsToResponse 将收集的所有 parts 合并到 Gemini 响应中
// 这个函数会合并所有类型的 parts：text、thinking、functionCall、inlineData 等
// 保持原始顺序，只合并连续的普通 text parts
func mergeCollectedPartsToResponse(response map[string]any, collectedParts []map[string]any) map[string]any {
	if len(collectedParts) == 0 {
		return response
	}

	result, existingParts, setParts := getOrCreateGeminiParts(response)

	var mergedParts []any
	var textBuffer strings.Builder
	var hasText bool
	flushTextBuffer := func() {
		if hasText {
			mergedParts = append(mergedParts, map[string]any{"text": textBuffer.String()})
			textBuffer.Reset()
			hasText = false
		}
	}
	for _, part := range collectedParts {
		// Only a bare text part is mergeable. Signed text, explicit thought
		// flags, and unknown fields carry boundaries that must survive intact.
		if text, ok := part["text"].(string); ok && len(part) == 1 {
			_, _ = textBuffer.WriteString(text)
			hasText = true
			continue
		}
		flushTextBuffer()
		mergedParts = append(mergedParts, part)
	}
	flushTextBuffer()

	if len(mergedParts) == 0 {
		mergedParts = existingParts
	}

	setParts(mergedParts)
	return result
}

// antigravityStatusClientClosed 是客户端在上游响应前断开时回写的状态码（499 client closed request）。
const antigravityStatusClientClosed = 499

func (s *AntigravityGatewayService) writeClaudeError(c *gin.Context, status int, errType, message string) error {
	MarkResponseCommitted(c)
	c.JSON(status, gin.H{
		"type":  "error",
		"error": gin.H{"type": errType, "message": message},
	})
	return fmt.Errorf("%s", message)
}

// WriteMappedClaudeError 导出版本，供 handler 层使用（如 fallback 错误处理）
func (s *AntigravityGatewayService) WriteMappedClaudeError(c *gin.Context, account *Account, upstreamStatus int, upstreamRequestID string, body []byte) error {
	return s.writeMappedClaudeError(c, account, upstreamStatus, upstreamRequestID, body)
}

func (s *AntigravityGatewayService) writeMappedClaudeError(c *gin.Context, account *Account, upstreamStatus int, upstreamRequestID string, body []byte) error {
	MarkResponseCommitted(c)
	upstreamMsg := strings.TrimSpace(extractUpstreamErrorMessage(body))
	upstreamMsg = sanitizeUpstreamErrorMessage(upstreamMsg)
	logBody, maxBytes := s.getLogConfig()
	upstreamDetail := s.getUpstreamErrorDetail(body)
	setOpsUpstreamError(c, upstreamStatus, upstreamMsg, upstreamDetail)
	appendOpsUpstreamError(c, OpsUpstreamErrorEvent{
		ProxyID:            opsUpstreamProxyID(account),
		ProxyName:          opsUpstreamProxyName(account),
		Platform:           account.Platform,
		AccountID:          account.ID,
		AccountName:        account.Name,
		UpstreamStatusCode: upstreamStatus,
		UpstreamRequestID:  upstreamRequestID,
		Kind:               "http_error",
		Message:            upstreamMsg,
		Detail:             upstreamDetail,
	})

	// 记录上游错误详情便于排障（可选：由配置控制；不回显到客户端）
	if logBody {
		logger.LegacyPrintf("service.antigravity_gateway", "[antigravity-Forward] upstream_error status=%d body=%s", upstreamStatus, truncateForLog(body, maxBytes))
	}

	// 检查错误透传规则
	if ptStatus, ptErrType, ptErrMsg, matched := applyErrorPassthroughRule(
		c, account.Platform, upstreamStatus, body,
		0, "", "",
	); matched {
		c.JSON(ptStatus, gin.H{
			"type":  "error",
			"error": gin.H{"type": ptErrType, "message": ptErrMsg},
		})
		if upstreamMsg == "" {
			return fmt.Errorf("upstream error: %d", upstreamStatus)
		}
		return fmt.Errorf("upstream error: %d message=%s", upstreamStatus, upstreamMsg)
	}

	var statusCode int
	var errType, errMsg string

	switch upstreamStatus {
	case 400:
		statusCode = http.StatusBadRequest
		errType = "invalid_request_error"
		errMsg = getPassthroughOrDefault(upstreamMsg, "Invalid request")
	case 401:
		statusCode = http.StatusBadGateway
		errType = "authentication_error"
		errMsg = "Upstream authentication failed"
	case 403:
		statusCode = http.StatusBadGateway
		errType = "permission_error"
		errMsg = "Upstream access forbidden"
	case 429:
		statusCode = http.StatusTooManyRequests
		errType = "rate_limit_error"
		errMsg = "Upstream rate limit exceeded"
	case 529:
		statusCode = http.StatusServiceUnavailable
		errType = "overloaded_error"
		errMsg = "Upstream service overloaded"
	default:
		statusCode = http.StatusBadGateway
		errType = "upstream_error"
		errMsg = "Upstream request failed"
	}

	c.JSON(statusCode, gin.H{
		"type":  "error",
		"error": gin.H{"type": errType, "message": errMsg},
	})
	if upstreamMsg == "" {
		return fmt.Errorf("upstream error: %d", upstreamStatus)
	}
	return fmt.Errorf("upstream error: %d message=%s", upstreamStatus, upstreamMsg)
}

func (s *AntigravityGatewayService) writeGoogleError(c *gin.Context, status int, message string) error {
	MarkResponseCommitted(c)
	statusStr := "UNKNOWN"
	switch status {
	case 400:
		statusStr = "INVALID_ARGUMENT"
	case 404:
		statusStr = "NOT_FOUND"
	case 429:
		statusStr = "RESOURCE_EXHAUSTED"
	case antigravityStatusClientClosed:
		statusStr = "CANCELLED"
	case 500:
		statusStr = "INTERNAL"
	case 502, 503:
		statusStr = "UNAVAILABLE"
	}

	c.JSON(status, gin.H{
		"error": gin.H{
			"code":    status,
			"message": message,
			"status":  statusStr,
		},
	})
	return fmt.Errorf("%s", message)
}

// collectClaudeStreamResponse 收集上游流式响应，转换为 Claude 非流式格式返回
// 用于处理客户端非流式请求但上游只支持流式的情况
func (s *AntigravityGatewayService) collectClaudeStreamResponse(c *gin.Context, resp *http.Response, startTime time.Time, originalModel string) ([]byte, *antigravityStreamResult, error) {
	claudeResp, _, result, err := s.collectClaudeStreamResponseWithThoughts(c, resp, startTime, originalModel)
	return claudeResp, result, err
}

// collectClaudeStreamResponseWithThoughts 与 collectClaudeStreamResponse 相同，额外返回
// 上游 usageMetadata.thoughtsTokenCount。Claude 线格式不携带该明细，OpenAI 兼容层用它
// 报告 reasoning_tokens。
func (s *AntigravityGatewayService) collectClaudeStreamResponseWithThoughts(c *gin.Context, resp *http.Response, startTime time.Time, originalModel string) ([]byte, int, *antigravityStreamResult, error) {
	finalResponse, result, err := s.collectAntigravityStreamResponse(c, resp, startTime)
	if err != nil {
		return nil, 0, result, err
	}
	if candidates, ok := finalResponse["candidates"].([]any); ok && len(candidates) > 0 {
		if cand, ok := candidates[0].(map[string]any); ok && cand["finishReason"] == "MALFORMED_FUNCTION_CALL" {
			result.usageIncomplete = true
			return nil, 0, result, antigravity.ErrMalformedFunctionCall
		}
	}
	geminiBody, err := json.Marshal(finalResponse)
	if err != nil {
		result.usageIncomplete = true
		return nil, 0, result, fmt.Errorf("failed to marshal gemini response: %w", err)
	}
	claudeResp, _, err := antigravity.TransformGeminiToClaude(geminiBody, originalModel)
	if err != nil {
		result.usageIncomplete = true
		return nil, 0, result, fmt.Errorf("failed to parse upstream response: %w", err)
	}
	thoughts := gjson.GetBytes(geminiBody, "usageMetadata.thoughtsTokenCount")
	if !thoughts.Exists() {
		thoughts = gjson.GetBytes(geminiBody, "response.usageMetadata.thoughtsTokenCount")
	}
	return claudeResp, int(thoughts.Int()), result, nil
}

// handleClaudeStreamToNonStreaming 收集上游流式响应，转换为 Claude 非流式格式返回
// 用于处理客户端非流式请求但上游只支持流式的情况
func (s *AntigravityGatewayService) handleClaudeStreamToNonStreaming(c *gin.Context, resp *http.Response, startTime time.Time, originalModel string) (*antigravityStreamResult, error) {
	claudeResp, streamRes, err := s.collectClaudeStreamResponse(c, resp, startTime, originalModel)
	if err != nil {
		var failoverErr *UpstreamFailoverError
		if errors.As(err, &failoverErr) {
			return streamRes, err
		}

		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return streamRes, err
		}

		errMsg := "Failed to parse upstream response"
		errType := "upstream_error"
		if strings.Contains(err.Error(), "stream data interval timeout") {
			errMsg = "Upstream stream data interval timeout"
			errType = "upstream_timeout"
		} else if errors.Is(err, bufio.ErrTooLong) {
			errMsg = "Upstream response line too long"
			errType = "response_too_large"
		}

		_ = s.writeClaudeError(c, http.StatusBadGateway, errType, errMsg)
		return streamRes, err
	}
	c.Data(http.StatusOK, "application/json", claudeResp)
	return streamRes, nil
}

// streamGeminiSSEAsClaude 把上游 Gemini SSE 转换为 Claude SSE 写给客户端。
// 每读到一行上游 SSE 先交给 observeLine，由调用方记录它需要的上游信息。
// opts 与非流式 antigravity.TransformGeminiToClaudeWithOptions 的选项含义相同；零值不改变输出。
func streamGeminiSSEAsClaude(c *gin.Context, resp *http.Response, startTime time.Time, originalModel string, cfg *config.Config, observeLine func(line string), opts antigravity.ResponseTransformOptions) (*antigravityStreamResult, error) {
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)

	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		return nil, errors.New("streaming not supported")
	}

	processor := antigravity.NewStreamingProcessor(originalModel)
	processor.SetThinkingSignaturePrefix(opts.ThinkingSignaturePrefix)
	processor.SetDropTextSignatures(opts.DropTextSignatures)
	var firstTokenMs *int
	// 使用 Scanner 并限制单行大小，避免 ReadString 无上限导致 OOM
	scanner := bufio.NewScanner(resp.Body)
	maxLineSize := defaultMaxLineSize
	if cfg != nil && cfg.Gateway.MaxLineSize > 0 {
		maxLineSize = cfg.Gateway.MaxLineSize
	}
	scanBuf := getSSEScannerBuf64K()
	scanner.Buffer(scanBuf[:0], maxLineSize)
	scanner.Split(newBoundedSSESplit(cfg, maxLineSize, nil))

	// 辅助函数：转换 antigravity.ClaudeUsage 到 service.ClaudeUsage
	convertUsage := func(agUsage *antigravity.ClaudeUsage) *ClaudeUsage {
		if agUsage == nil {
			return &ClaudeUsage{}
		}
		return &ClaudeUsage{
			InputTokens:              agUsage.InputTokens,
			OutputTokens:             agUsage.OutputTokens,
			CacheCreationInputTokens: agUsage.CacheCreationInputTokens,
			CacheReadInputTokens:     agUsage.CacheReadInputTokens,
		}
	}

	type scanEvent struct {
		line string
		err  error
	}
	// 独立 goroutine 读取上游，避免读取阻塞影响超时处理
	events := make(chan scanEvent, 16)
	done := make(chan struct{})
	queueBudget := newSSEQueueBudget(cfg)
	sendEvent := func(ev scanEvent) bool {
		if !queueBudget.acquire(len(ev.line), done) {
			return false
		}
		select {
		case events <- ev:
			return true
		case <-done:
			queueBudget.release(len(ev.line))
			return false
		}
	}
	var lastReadAt int64
	atomic.StoreInt64(&lastReadAt, time.Now().UnixNano())
	go func(scanBuf *sseScannerBuf64K) {
		defer putSSEScannerBuf64K(scanBuf)
		defer close(events)
		for scanner.Scan() {
			atomic.StoreInt64(&lastReadAt, time.Now().UnixNano())
			if !sendEvent(scanEvent{line: scanner.Text()}) {
				return
			}
		}
		if err := scanner.Err(); err != nil {
			_ = sendEvent(scanEvent{err: err})
		}
	}(scanBuf)
	defer close(done)

	streamInterval := time.Duration(0)
	if cfg != nil && cfg.Gateway.StreamDataIntervalTimeout > 0 {
		streamInterval = time.Duration(cfg.Gateway.StreamDataIntervalTimeout) * time.Second
	}
	var intervalTicker *time.Ticker
	if streamInterval > 0 {
		intervalTicker = time.NewTicker(streamInterval)
		defer intervalTicker.Stop()
	}
	var intervalCh <-chan time.Time
	if intervalTicker != nil {
		intervalCh = intervalTicker.C
	}

	// 下游 keepalive：防止代理/Cloudflare Tunnel 因连接空闲而断开
	keepaliveInterval := time.Duration(0)
	if cfg != nil && cfg.Gateway.StreamKeepaliveInterval > 0 {
		keepaliveInterval = time.Duration(cfg.Gateway.StreamKeepaliveInterval) * time.Second
	}
	var keepaliveTicker *time.Ticker
	if keepaliveInterval > 0 {
		keepaliveTicker = time.NewTicker(keepaliveInterval)
		defer keepaliveTicker.Stop()
	}
	var keepaliveCh <-chan time.Time
	if keepaliveTicker != nil {
		keepaliveCh = keepaliveTicker.C
	}
	lastDataAt := time.Now()

	cw := newAntigravityClientWriter(c.Writer, flusher, "antigravity claude")

	// 仅发送一次错误事件，避免多次写入导致协议混乱
	errorEventSent := false
	sendErrorEvent := func(reason string) {
		if errorEventSent || cw.Disconnected() {
			return
		}
		errorEventSent = true
		_, _ = fmt.Fprintf(c.Writer, "event: error\ndata: {\"error\":\"%s\"}\n\n", reason)
		flusher.Flush()
	}

	// finishUsage 是获取 processor 最终 usage 的辅助函数
	finishUsage := func() *ClaudeUsage {
		_, agUsage := processor.Finish()
		return convertUsage(agUsage)
	}

	for {
		select {
		case ev, ok := <-events:
			if ok {
				queueBudget.release(len(ev.line))
			}
			if !ok {
				// 上游完成，发送结束事件
				finalEvents, agUsage := processor.Finish()
				if len(finalEvents) > 0 {
					cw.Write(finalEvents)
				} else if !processor.MessageStartSent() && !cw.Disconnected() {
					// 整个流未收到任何可解析的上游数据（全部 SSE 行均无法被 JSON 解析），
					// 触发 failover 在同账号重试，避免向客户端发出缺少 message_start 的残缺流
					logger.LegacyPrintf("service.antigravity_gateway", "[antigravity-Claude-Stream] empty stream response (no valid events parsed), triggering failover")
					return nil, &UpstreamFailoverError{
						StatusCode:             http.StatusBadGateway,
						ResponseBody:           []byte(`{"error":"empty stream response from upstream"}`),
						RetryableOnSameAccount: true,
					}
				}
				return &antigravityStreamResult{usage: convertUsage(agUsage), firstTokenMs: firstTokenMs, clientDisconnect: cw.Disconnected()}, nil
			}
			if ev.err != nil {
				if disconnect, handled := handleStreamReadError(ev.err, cw.Disconnected(), "antigravity claude"); handled {
					return &antigravityStreamResult{usage: finishUsage(), firstTokenMs: firstTokenMs, clientDisconnect: disconnect}, nil
				}
				if errors.Is(ev.err, bufio.ErrTooLong) {
					logger.LegacyPrintf("service.antigravity_gateway", "SSE line too long (antigravity): max_size=%d error=%v", maxLineSize, ev.err)
					sendErrorEvent("response_too_large")
					return &antigravityStreamResult{usage: convertUsage(nil), firstTokenMs: firstTokenMs}, ev.err
				}
				sendErrorEvent("stream_read_error")
				return nil, fmt.Errorf("stream read error: %w", ev.err)
			}

			lastDataAt = time.Now()
			observeLine(ev.line)

			// 处理 SSE 行，转换为 Claude 格式
			claudeEvents := processor.ProcessLine(strings.TrimRight(ev.line, "\r\n"))
			if len(claudeEvents) > 0 {
				if firstTokenMs == nil {
					ms := int(time.Since(startTime).Milliseconds())
					firstTokenMs = &ms
				}
				cw.Write(claudeEvents)
			}

		case <-intervalCh:
			lastRead := time.Unix(0, atomic.LoadInt64(&lastReadAt))
			if time.Since(lastRead) < streamInterval {
				continue
			}
			if cw.Disconnected() {
				logger.LegacyPrintf("service.antigravity_gateway", "Upstream timeout after client disconnect (antigravity claude), returning collected usage")
				return &antigravityStreamResult{usage: finishUsage(), firstTokenMs: firstTokenMs, clientDisconnect: true}, nil
			}
			logger.LegacyPrintf("service.antigravity_gateway", "Stream data interval timeout (antigravity)")
			sendErrorEvent("stream_timeout")
			return &antigravityStreamResult{usage: convertUsage(nil), firstTokenMs: firstTokenMs}, fmt.Errorf("stream data interval timeout")

		case <-keepaliveCh:
			if cw.Disconnected() {
				continue
			}
			if time.Since(lastDataAt) < keepaliveInterval {
				continue
			}
			// SSE ping 事件：Anthropic 原生格式，客户端会正确处理，
			// 同时保持连接活跃防止 Cloudflare Tunnel 等代理断开
			if !cw.Fprintf("event: ping\ndata: {\"type\": \"ping\"}\n\n") {
				logger.LegacyPrintf("service.antigravity_gateway", "Client disconnected during keepalive ping (antigravity claude), continuing to drain upstream for billing")
				continue
			}
		}
	}
}

func (s *AntigravityGatewayService) extractImageInputSize(body []byte) string {
	// 先用只含 generationConfig.imageConfig.imageSize 的最小结构解码：同样的字段名 / 标签 / 匹配规则，
	// 但跳过 contents 等大字段的物化。最小结构拿不到非空 imageSize 时，完整解码也不可能返回非空值
	// （成功的完整解码必然让最小解码看到同一个 imageSize），直接返回空串；拿到非空值时再走原来的完整解码，
	// 保留「请求其余字段类型不合法时返回空串」的原语义。
	var probe struct {
		GenerationConfig *struct {
			ImageConfig *struct {
				ImageSize string `json:"imageSize,omitempty"`
			} `json:"imageConfig,omitempty"`
		} `json:"generationConfig,omitempty"`
	}
	if err := json.Unmarshal(body, &probe); err != nil ||
		probe.GenerationConfig == nil || probe.GenerationConfig.ImageConfig == nil ||
		strings.TrimSpace(probe.GenerationConfig.ImageConfig.ImageSize) == "" {
		return ""
	}
	var req antigravity.GeminiRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return ""
	}

	if req.GenerationConfig != nil && req.GenerationConfig.ImageConfig != nil {
		return strings.TrimSpace(req.GenerationConfig.ImageConfig.ImageSize)
	}

	return ""
}

// isImageGenerationModel 判断模型是否为图片生成模型
// 支持的模型：gemini-3.1-flash-image, gemini-3.1-flash-lite-image, gemini-3-pro-image, gemini-2.5-flash-image 等
func isImageGenerationModel(model string) bool {
	modelLower := strings.ToLower(model)
	// 移除 models/ 前缀
	modelLower = strings.TrimPrefix(modelLower, "models/")

	// 精确匹配或前缀匹配
	return modelLower == "gemini-3.1-flash-image" ||
		modelLower == "gemini-3.1-flash-image-preview" ||
		strings.HasPrefix(modelLower, "gemini-3.1-flash-image-") ||
		modelLower == "gemini-3.1-flash-lite-image" ||
		strings.HasPrefix(modelLower, "gemini-3.1-flash-lite-image-") ||
		modelLower == "gemini-3-pro-image" ||
		modelLower == "gemini-3-pro-image-preview" ||
		strings.HasPrefix(modelLower, "gemini-3-pro-image-") ||
		modelLower == "gemini-2.5-flash-image" ||
		modelLower == "gemini-2.5-flash-image-preview" ||
		strings.HasPrefix(modelLower, "gemini-2.5-flash-image-")
}
