package service

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/gin-gonic/gin"
)

type antigravityCompatStreamAdapter interface {
	Emit(*apicompat.AnthropicStreamEvent, *antigravityClientWriter)
	Finalize(*antigravityClientWriter)
	WriteError(*antigravityClientWriter, string)
}

type antigravityChatStreamAdapter struct {
	anthropicState *apicompat.AnthropicEventToResponsesState
	chatState      *apicompat.ResponsesEventToChatState
}

func newAntigravityChatStreamAdapter(model string, includeUsage bool) *antigravityChatStreamAdapter {
	anthropicState := apicompat.NewAnthropicEventToResponsesState()
	anthropicState.Model = model
	anthropicState.DeltaOnly = true
	chatState := apicompat.NewResponsesEventToChatState()
	chatState.Model = model
	chatState.IncludeUsage = includeUsage
	return &antigravityChatStreamAdapter{
		anthropicState: anthropicState,
		chatState:      chatState,
	}
}

func (a *antigravityChatStreamAdapter) Emit(event *apicompat.AnthropicStreamEvent, writer *antigravityClientWriter) {
	for _, responseEvent := range apicompat.AnthropicEventToResponsesEvents(event, a.anthropicState) {
		a.emitResponseEvent(&responseEvent, writer)
	}
}

func (a *antigravityChatStreamAdapter) Finalize(writer *antigravityClientWriter) {
	for _, responseEvent := range apicompat.FinalizeAnthropicResponsesStream(a.anthropicState) {
		a.emitResponseEvent(&responseEvent, writer)
	}
	for _, chunk := range apicompat.FinalizeResponsesChatStream(a.chatState) {
		if data, err := apicompat.ChatChunkToSSE(chunk); err == nil {
			writer.Write([]byte(data))
		}
	}
	writer.Write([]byte("data: [DONE]\n\n"))
}

func (a *antigravityChatStreamAdapter) WriteError(writer *antigravityClientWriter, reason string) {
	writer.Fprintf("data: {\"error\":{\"message\":%q,\"type\":\"upstream_error\"}}\n\n", reason)
}

func (a *antigravityChatStreamAdapter) emitResponseEvent(event *apicompat.ResponsesStreamEvent, writer *antigravityClientWriter) {
	for _, chunk := range apicompat.ResponsesEventToChatChunks(event, a.chatState) {
		if data, err := apicompat.ChatChunkToSSE(chunk); err == nil {
			writer.Write([]byte(data))
		}
	}
}

type antigravityResponsesStreamAdapter struct {
	anthropicState *apicompat.AnthropicEventToResponsesState
}

func newAntigravityResponsesStreamAdapter(model string) *antigravityResponsesStreamAdapter {
	state := apicompat.NewAnthropicEventToResponsesState()
	state.Model = model
	return &antigravityResponsesStreamAdapter{anthropicState: state}
}

func (a *antigravityResponsesStreamAdapter) Emit(event *apicompat.AnthropicStreamEvent, writer *antigravityClientWriter) {
	for _, responseEvent := range apicompat.AnthropicEventToResponsesEvents(event, a.anthropicState) {
		a.emitResponseEvent(responseEvent, writer)
	}
}

func (a *antigravityResponsesStreamAdapter) Finalize(writer *antigravityClientWriter) {
	for _, responseEvent := range apicompat.FinalizeAnthropicResponsesStream(a.anthropicState) {
		a.emitResponseEvent(responseEvent, writer)
	}
}

func (a *antigravityResponsesStreamAdapter) WriteError(writer *antigravityClientWriter, reason string) {
	if a.anthropicState.CompletedSent {
		return
	}
	state := a.anthropicState
	state.CompletedSent = true
	event := apicompat.ResponsesStreamEvent{
		Type: "response.failed", SequenceNumber: state.SequenceNumber,
		Response: &apicompat.ResponsesResponse{
			ID: state.ResponseID, Object: "response", CreatedAt: state.Created, Model: state.Model,
			Status: "failed", Output: []apicompat.ResponsesOutput{},
			Error: &apicompat.ResponsesError{Code: "upstream_error", Message: reason},
		},
	}
	state.SequenceNumber++
	a.emitResponseEvent(event, writer)
}

func (a *antigravityResponsesStreamAdapter) emitResponseEvent(event apicompat.ResponsesStreamEvent, writer *antigravityClientWriter) {
	if data, err := apicompat.ResponsesEventToSSE(event); err == nil {
		writer.Write([]byte(data))
	}
}

type antigravityCompatScanEvent struct {
	line string
	err  error
}

type antigravityCompatStreamSession struct {
	processor                   *antigravity.StreamingProcessor
	adapter                     antigravityCompatStreamAdapter
	writer                      *antigravityClientWriter
	usage                       *ClaudeUsage
	pendingEvents               []apicompat.AnthropicStreamEvent
	firstTokenMs                *int
	startTime                   time.Time
	meaningfulData              bool
	preContentKeepaliveSent     bool
	preContentKeepaliveInterval time.Duration
}

const (
	antigravityCompatPreContentKeepaliveInterval = 15 * time.Second
	// Allow slow first tokens, but do not let comment-only streams reset the idle timer forever.
	antigravityCompatPreContentMaxWait = 2 * time.Minute
)

func newAntigravityCompatStreamSession(
	model string,
	startTime time.Time,
	adapter antigravityCompatStreamAdapter,
	writer *antigravityClientWriter,
) *antigravityCompatStreamSession {
	return &antigravityCompatStreamSession{
		processor:                   antigravity.NewStreamingProcessor(model),
		adapter:                     adapter,
		writer:                      writer,
		usage:                       &ClaudeUsage{},
		startTime:                   startTime,
		preContentKeepaliveInterval: antigravityCompatPreContentKeepaliveInterval,
	}
}

func (s *antigravityCompatStreamSession) consume(line string) {
	for _, event := range s.processor.ProcessLineEvents(line) {
		s.emitOrBuffer(event)
	}
}

// errAntigravityCompatNoContent 表示上游流正常结束但没有任何可下发的内容。
var errAntigravityCompatNoContent = errors.New("upstream stream had no content")

func (s *antigravityCompatStreamSession) hasMeaningfulData() bool {
	return s.meaningfulData || s.processor.HasContent()
}

func (s *antigravityCompatStreamSession) writePreContentKeepalive(now time.Time) {
	// Intentional tradeoff: this commits HTTP 200 after the keepalive interval, so later upstream
	// failures cannot fail over; report them as SSE errors to the client instead.
	if s.hasMeaningfulData() || s.writer.Disconnected() || (!s.preContentKeepaliveSent && now.Sub(s.startTime) < s.preContentKeepaliveInterval) {
		return
	}
	if s.writer.Write([]byte(": ping\n\n")) {
		s.preContentKeepaliveSent = true
	}
}

func (s *antigravityCompatStreamSession) finish() (*antigravityStreamResult, error) {
	events, _ := s.processor.FinishEvents()
	if err := s.processor.Err(); err != nil {
		return s.collectResult(s.writer.Disconnected()), err
	}
	for _, event := range events {
		s.emitOrBuffer(event)
	}
	if !s.hasMeaningfulData() {
		return s.collectResult(s.writer.Disconnected()), errAntigravityCompatNoContent
	}
	s.adapter.Finalize(s.writer)
	return s.result(s.writer.Disconnected()), nil
}

func (s *antigravityCompatStreamSession) collectResult(clientDisconnect bool) *antigravityStreamResult {
	result := s.result(clientDisconnect)
	result.usageIncomplete = true
	return result
}

func (s *antigravityCompatStreamSession) result(clientDisconnect bool) *antigravityStreamResult {
	mergeAntigravityCompatUsage(s.usage, s.processor.Usage())
	return &antigravityStreamResult{
		usage: s.usage, firstTokenMs: s.firstTokenMs, clientDisconnect: clientDisconnect,
	}
}

func (s *antigravityCompatStreamSession) emitOrBuffer(event apicompat.AnthropicStreamEvent) {
	if s.meaningfulData {
		s.adapter.Emit(&event, s.writer)
		return
	}

	s.pendingEvents = append(s.pendingEvents, event)
	if !isMeaningfulAntigravityCompatEvent(&event) {
		return
	}

	s.meaningfulData = true
	ms := int(time.Since(s.startTime).Milliseconds())
	s.firstTokenMs = &ms
	for i := range s.pendingEvents {
		s.adapter.Emit(&s.pendingEvents[i], s.writer)
	}
	s.pendingEvents = nil
}

func isMeaningfulAntigravityCompatEvent(event *apicompat.AnthropicStreamEvent) bool {
	if event == nil {
		return false
	}
	if event.ContentBlock != nil {
		block := event.ContentBlock
		return block.Type == "tool_use" ||
			block.Text != "" ||
			block.Thinking != "" ||
			block.Source != nil
	}
	if event.Delta != nil {
		delta := event.Delta
		return delta.Text != "" ||
			delta.PartialJSON != "" ||
			delta.Thinking != ""
	}
	return false
}

func mergeAntigravityCompatUsage(dst *ClaudeUsage, src *antigravity.ClaudeUsage) {
	if dst == nil || src == nil {
		return
	}
	dst.InputTokens = src.InputTokens
	dst.OutputTokens = src.OutputTokens
	dst.CacheCreationInputTokens = src.CacheCreationInputTokens
	dst.CacheReadInputTokens = src.CacheReadInputTokens
	dst.ImageOutputTokens = src.ImageOutputTokens
}

func (s *AntigravityGatewayService) handleAntigravityCompatStream(
	c *gin.Context,
	resp *http.Response,
	startTime time.Time,
	originalModel string,
	adapter antigravityCompatStreamAdapter,
	prefix string,
) (*antigravityStreamResult, error) {
	return s.handleAntigravityCompatStreamWithKeepaliveInterval(
		c,
		resp,
		startTime,
		originalModel,
		adapter,
		prefix,
		antigravityCompatPreContentKeepaliveInterval,
		s.antigravityCompatPreContentMaxWait(),
	)
}

// handleAntigravityCompatStreamAfterHeaders starts reading an upstream HTTP 200 SSE
// stream while keeping startTime for TTFT measurement and anchoring the pre-content
// deadline at response-header arrival rather than request start.
func (s *AntigravityGatewayService) handleAntigravityCompatStreamAfterHeaders(
	c *gin.Context,
	resp *http.Response,
	startTime time.Time,
	originalModel string,
	adapter antigravityCompatStreamAdapter,
	prefix string,
) (*antigravityStreamResult, error) {
	return s.handleAntigravityCompatStreamWithTiming(
		c,
		resp,
		startTime,
		time.Now(),
		originalModel,
		adapter,
		prefix,
		s.antigravityCompatPreContentKeepaliveInterval(),
		s.antigravityCompatPreContentMaxWait(),
	)
}

func (s *AntigravityGatewayService) handleAntigravityCompatStreamWithKeepaliveInterval(
	c *gin.Context, resp *http.Response, startTime time.Time, originalModel string,
	adapter antigravityCompatStreamAdapter, prefix string, interval, maxPreContentWait time.Duration,
) (*antigravityStreamResult, error) {
	return s.handleAntigravityCompatStreamWithTiming(c, resp, startTime, startTime, originalModel, adapter, prefix, interval, maxPreContentWait)
}

func (s *AntigravityGatewayService) handleAntigravityCompatStreamWithTiming(
	c *gin.Context, resp *http.Response, startTime, streamStart time.Time, originalModel string,
	adapter antigravityCompatStreamAdapter, prefix string, interval, maxPreContentWait time.Duration,
) (*antigravityStreamResult, error) {
	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		return nil, errors.New("streaming not supported")
	}

	writer := newAntigravityClientWriter(c.Writer, flusher, prefix)
	s.configureStreamWriter(c, writer)
	writer.beforeFirstWrite = func() {
		c.Header("Content-Type", "text/event-stream")
		c.Header("Cache-Control", "no-cache")
		c.Header("Connection", "keep-alive")
		c.Header("X-Accel-Buffering", "no")
		c.Status(http.StatusOK)
	}
	session := newAntigravityCompatStreamSession(originalModel, startTime, adapter, writer)
	session.preContentKeepaliveSent = IsResponseCommitted(c) && c.Writer.Written()
	session.preContentKeepaliveInterval = interval
	events, stopScanner, maxLineSize, queueBudget := s.startAntigravityCompatScanner(resp.Body)
	defer stopScanner()

	timeout := s.antigravityCompatStreamTimeout()
	timeoutTimer, timeoutCh := newAntigravityCompatTimer(timeout)
	if timeoutTimer != nil {
		defer timeoutTimer.Stop()
	}
	keepaliveTicker, keepaliveCh := s.newAntigravityCompatKeepaliveTicker()
	if keepaliveTicker != nil {
		defer keepaliveTicker.Stop()
	}
	keepaliveStart := startTime
	if session.preContentKeepaliveSent {
		keepaliveStart = streamStart
	}
	preContentDelay := time.Until(keepaliveStart.Add(interval))
	if preContentDelay < 0 {
		preContentDelay = 0
	}
	preContentTimer := time.NewTimer(preContentDelay)
	defer preContentTimer.Stop()
	preContentDeadline := streamStart.Add(maxPreContentWait)
	deadlineDelay := time.Until(preContentDeadline)
	if deadlineDelay < 0 {
		deadlineDelay = 0
	}
	deadlineTimer := time.NewTimer(deadlineDelay)
	defer deadlineTimer.Stop()
	preContentTimeout := func() (*antigravityStreamResult, error) {
		if session.preContentKeepaliveSent {
			writeAntigravityCompatStreamError(c, adapter, writer, "stream_timeout")
			return session.collectResult(false), newAntigravityCompatCommittedNoContentError("pre-content stream timeout")
		}
		return nil, antigravityCompatEmptyStreamError()
	}

	for {
		select {
		case event, open := <-events:
			if open {
				queueBudget.release(len(event.line))
			}
			if !session.hasMeaningfulData() && !writer.Disconnected() && !time.Now().Before(preContentDeadline) {
				return preContentTimeout()
			}
			if !open {
				result, err := session.finish()
				if err != nil {
					return s.handleAntigravityCompatReadError(c, session, err, maxLineSize, prefix)
				}
				result.clientDisconnect = result.clientDisconnect || antigravityRequestCanceled(c)
				return result, nil
			}
			if event.err != nil {
				return s.handleAntigravityCompatReadError(c, session, event.err, maxLineSize, prefix)
			}
			resetAntigravityCompatTimer(timeoutTimer, timeout)
			s.observeAntigravityGeminiSSELine(c, event.line)
			session.consume(event.line)
			if err := session.processor.Err(); err != nil {
				return s.handleAntigravityCompatReadError(c, session, err, maxLineSize, prefix)
			}

		case <-timeoutCh:
			if writer.Disconnected() {
				return session.collectResult(true), nil
			}
			if !session.hasMeaningfulData() {
				return preContentTimeout()
			}
			return s.handleAntigravityCompatReadError(c, session, errors.New("stream data interval timeout"), maxLineSize, prefix)

		case <-keepaliveCh:
			if session.hasMeaningfulData() && !writer.Disconnected() {
				writer.Write([]byte(": ping\n\n"))
			}
		case now := <-preContentTimer.C:
			if !session.hasMeaningfulData() && !writer.Disconnected() && !now.Before(preContentDeadline) {
				return preContentTimeout()
			}
			session.writePreContentKeepalive(now)
			if !session.hasMeaningfulData() && !writer.Disconnected() {
				preContentTimer.Reset(interval)
			}
		case <-deadlineTimer.C:
			if !session.hasMeaningfulData() && !writer.Disconnected() {
				return preContentTimeout()
			}
		}
	}
}

func handleAntigravityCompatEmptyStream(c *gin.Context, session *antigravityCompatStreamSession) (*antigravityStreamResult, error) {
	if session.preContentKeepaliveSent {
		writeAntigravityCompatStreamError(c, session.adapter, session.writer, "empty_stream")
		return session.collectResult(false), newAntigravityCompatCommittedNoContentError("empty Antigravity compatibility stream after keepalive")
	}
	return nil, antigravityCompatEmptyStreamError()
}

func (s *AntigravityGatewayService) startAntigravityCompatScanner(
	body io.Reader,
) (<-chan antigravityCompatScanEvent, func(), int, *sseQueueBudget) {
	maxLineSize := defaultMaxLineSize
	if s.settingService != nil && s.settingService.cfg != nil && s.settingService.cfg.Gateway.MaxLineSize > 0 {
		maxLineSize = s.settingService.cfg.Gateway.MaxLineSize
	}
	scanner := bufio.NewScanner(body)
	scanBuf := getSSEScannerBuf64K()
	scanner.Buffer(scanBuf[:0], maxLineSize)
	scanner.Split(newBoundedSSESplit(s.antigravitySSEConfig(), maxLineSize, nil))

	queueBudget := newSSEQueueBudget(s.antigravitySSEConfig())
	events := make(chan antigravityCompatScanEvent, 16)
	done := make(chan struct{})
	go func() {
		defer putSSEScannerBuf64K(scanBuf)
		defer close(events)
		send := func(event antigravityCompatScanEvent) bool {
			if !queueBudget.acquire(len(event.line), done) {
				return false
			}
			select {
			case events <- event:
				return true
			case <-done:
				queueBudget.release(len(event.line))
				return false
			}
		}
		for scanner.Scan() {
			if !send(antigravityCompatScanEvent{line: scanner.Text()}) {
				return
			}
		}
		if err := scanner.Err(); err != nil {
			send(antigravityCompatScanEvent{err: err})
		}
	}()
	return events, func() { close(done) }, maxLineSize, queueBudget
}

func (s *AntigravityGatewayService) antigravityCompatStreamTimeout() time.Duration {
	if s.settingService == nil || s.settingService.cfg == nil {
		return 0
	}
	return time.Duration(s.settingService.cfg.Gateway.StreamDataIntervalTimeout) * time.Second
}

func (s *AntigravityGatewayService) antigravityCompatPreContentKeepaliveInterval() time.Duration {
	interval := antigravityCompatPreContentKeepaliveInterval
	if s.settingService != nil && s.settingService.cfg != nil {
		configured := time.Duration(s.settingService.cfg.Gateway.StreamKeepaliveInterval) * time.Second
		if configured > 0 && configured < interval {
			interval = configured
		}
	}
	return interval
}

func (s *AntigravityGatewayService) antigravityCompatPreContentMaxWait() time.Duration {
	if timeout := s.antigravityCompatStreamTimeout(); timeout > antigravityCompatPreContentMaxWait {
		return timeout
	}
	return antigravityCompatPreContentMaxWait
}

func (s *AntigravityGatewayService) newAntigravityCompatKeepaliveTicker() (*time.Ticker, <-chan time.Time) {
	if s.settingService == nil || s.settingService.cfg == nil {
		return nil, nil
	}
	interval := time.Duration(s.settingService.cfg.Gateway.StreamKeepaliveInterval) * time.Second
	if interval <= 0 {
		return nil, nil
	}
	ticker := time.NewTicker(interval)
	return ticker, ticker.C
}

func newAntigravityCompatTimer(timeout time.Duration) (*time.Timer, <-chan time.Time) {
	if timeout <= 0 {
		return nil, nil
	}
	timer := time.NewTimer(timeout)
	return timer, timer.C
}

func resetAntigravityCompatTimer(timer *time.Timer, timeout time.Duration) {
	if timer == nil {
		return
	}
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
	timer.Reset(timeout)
}

func (s *AntigravityGatewayService) handleAntigravityCompatReadError(
	c *gin.Context,
	session *antigravityCompatStreamSession,
	err error,
	maxLineSize int,
	prefix string,
) (*antigravityStreamResult, error) {
	partial := session.collectResult(session.writer.Disconnected())
	if disconnect, handled := handleAntigravityStreamReadError(c, err, session.writer.Disconnected(), prefix); handled {
		partial.clientDisconnect = disconnect
		return partial, nil
	}
	// 首个内容前已发过 keepalive（HTTP 200 已提交）：无法再换号，改为 SSE 错误告知客户端，
	// 并用 committed-no-content 错误让上层释放粘性绑定。
	if !session.hasMeaningfulData() && session.preContentKeepaliveSent {
		reason := "stream_read_error"
		if errors.Is(err, errAntigravityCompatNoContent) {
			reason = "empty_stream"
		}
		writeAntigravityCompatStreamError(c, session.adapter, session.writer, reason)
		partial.clientDisconnect = false
		return partial, newAntigravityCompatCommittedNoContentError(fmt.Sprintf("antigravity compatibility stream had no content after keepalive: %v", err))
	}
	if !session.hasMeaningfulData() && !partial.usage.hasObservedTokens() {
		return nil, antigravityCompatEmptyStreamError()
	}
	reason := "stream_read_error"
	if errors.Is(err, bufio.ErrTooLong) {
		logger.LegacyPrintf("service.antigravity_gateway", "SSE line too long (%s): max_size=%d error=%v", prefix, maxLineSize, err)
		reason = "response_too_large"
	}
	if !session.hasMeaningfulData() {
		return partial, s.writeAntigravityCompatError(c, http.StatusBadGateway, "upstream_error", "Invalid or incomplete upstream stream")
	}
	writeAntigravityCompatStreamError(c, session.adapter, session.writer, reason)
	return partial, fmt.Errorf("stream read error: %w", err)
}

func writeAntigravityCompatStreamError(
	c *gin.Context,
	adapter antigravityCompatStreamAdapter,
	writer *antigravityClientWriter,
	reason string,
) {
	adapter.WriteError(writer, reason)
	MarkResponseCommitted(c)
}

func antigravityCompatEmptyStreamError() error {
	logger.LegacyPrintf("service.antigravity_gateway", "Empty Antigravity compatibility stream, triggering failover")
	return &UpstreamFailoverError{
		StatusCode:             http.StatusBadGateway,
		ResponseBody:           []byte(`{"error":"empty stream response from upstream"}`),
		RetryableOnSameAccount: true,
	}
}

func (s *AntigravityGatewayService) handleChatCompletionsStreamingFromAntigravity(
	c *gin.Context,
	resp *http.Response,
	startTime time.Time,
	originalModel string,
	includeUsage bool,
) (*antigravityStreamResult, error) {
	return s.handleAntigravityCompatStreamAfterHeaders(
		c,
		resp,
		startTime,
		originalModel,
		newAntigravityChatStreamAdapter(originalModel, includeUsage),
		"antigravity chat completions stream",
	)
}

func (s *AntigravityGatewayService) handleResponsesStreamingFromAntigravity(
	c *gin.Context,
	resp *http.Response,
	startTime time.Time,
	originalModel string,
) (*antigravityStreamResult, error) {
	return s.handleAntigravityCompatStreamAfterHeaders(
		c,
		resp,
		startTime,
		originalModel,
		newAntigravityResponsesStreamAdapter(originalModel),
		"antigravity responses stream",
	)
}
