package antigravity

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"strconv"
	"strings"
	"sync"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
)

var sseEventBufPool = sync.Pool{
	New: func() any {
		return bytes.NewBuffer(make([]byte, 0, 512))
	},
}

// BlockType 内容块类型
type BlockType int

const (
	BlockTypeNone BlockType = iota
	BlockTypeText
	BlockTypeThinking
	BlockTypeFunction
)

// UsageMapHook is a callback that can modify usage data before it's emitted in SSE events.
type UsageMapHook func(usageMap map[string]any)

// StreamingProcessor 流式响应处理器
type StreamingProcessor struct {
	blockType         BlockType
	blockIndex        int
	messageStartSent  bool
	messageStopSent   bool
	finished          bool
	finishReason      string
	responseID        string
	err               error
	usedTool          bool
	pendingSignature  string
	trailingSignature string
	originalModel     string
	webSearchQueries  []string
	groundingChunks   []GeminiGroundingChunk
	usageMapHook      UsageMapHook
	startUsage        any
	finalUsage        any
	// thinkingSignaturePrefix 加在 thinking 块签名前；tool_use 的签名不加。
	thinkingSignaturePrefix string
	// dropTextSignatures 见 ResponseTransformOptions.DropTextSignatures。
	dropTextSignatures bool

	// Gemini 的 prompt tokens 包含缓存命中，Claude 的 input tokens 不包含。
	promptTokens      int
	candidateTokens   int
	cacheReadTokens   int
	imageOutputTokens int
	// thinkingTokens 是输出中的思考部分（Gemini thoughtsTokenCount），
	// 只用于向 OpenAI 兼容下游报告 reasoning_tokens，不影响计费总量。
	thinkingTokens int
	hasContent     bool

	promptBlocked bool
	// visibleContent 表示已开始过 text 或 tool_use 块（思考块不算）。
	visibleContent bool
	// streamFailed 表示已发出 error 事件，之后不再输出任何事件。
	streamFailed bool
}

// NewStreamingProcessor 创建流式响应处理器
func NewStreamingProcessor(originalModel string) *StreamingProcessor {
	return &StreamingProcessor{
		blockType:     BlockTypeNone,
		originalModel: originalModel,
	}
}

// SetThinkingSignaturePrefix sets a prefix for the signatures of thinking blocks.
// tool_use signatures are not changed. An empty prefix keeps the output unchanged.
func (p *StreamingProcessor) SetThinkingSignaturePrefix(prefix string) {
	p.thinkingSignaturePrefix = prefix
}

// SetDropTextSignatures drops the signatures of text parts, so no empty thinking
// block is emitted to carry them. Thinking and tool_use signatures are kept.
func (p *StreamingProcessor) SetDropTextSignatures(drop bool) {
	p.dropTextSignatures = drop
}

// SetUsageMapHook 的额外字段由字节 API 保留；结构化 API 保留 AnthropicUsage 支持的字段。
func (p *StreamingProcessor) SetUsageMapHook(fn UsageMapHook) {
	p.usageMapHook = fn
}

func usageToMap(u ClaudeUsage) map[string]any {
	m := map[string]any{
		"input_tokens":  u.InputTokens,
		"output_tokens": u.OutputTokens,
	}
	if u.CacheCreationInputTokens > 0 {
		m["cache_creation_input_tokens"] = u.CacheCreationInputTokens
	}
	if u.CacheReadInputTokens > 0 {
		m["cache_read_input_tokens"] = u.CacheReadInputTokens
	}
	if u.ImageOutputTokens > 0 {
		m["image_output_tokens"] = u.ImageOutputTokens
	}
	return m
}

// ProcessLine 保留原有的 SSE 字节接口，错误由 Err 返回。
func (p *StreamingProcessor) ProcessLine(line string) []byte {
	return p.formatEvents(p.ProcessLineEvents(line))
}

// ProcessLineEvents 不发送最终终止事件；调用方必须继续读取尾部用量并调用 FinishEvents。
func (p *StreamingProcessor) ProcessLineEvents(line string) []apicompat.AnthropicStreamEvent {
	if p.finished || p.err != nil {
		return nil
	}
	line = strings.TrimSpace(line)
	if line == "" || !strings.HasPrefix(line, "data:") {
		return nil
	}

	data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
	if data == "" || data == "[DONE]" {
		return nil
	}

	v1Resp, err := parseGeminiResponse([]byte(data))
	if v1Resp != nil && v1Resp.Response.UsageMetadata != nil {
		metadata := v1Resp.Response.UsageMetadata
		// Counts are cumulative. Relays may split prompt/cache and output
		// usage across frames or repeat a previous snapshot at the end.
		p.promptTokens = max(p.promptTokens, metadata.PromptTokenCount)
		p.cacheReadTokens = max(p.cacheReadTokens, metadata.CachedContentTokenCount)
		p.candidateTokens = max(p.candidateTokens, metadata.CandidatesTokenCount)
		p.thinkingTokens = max(p.thinkingTokens, metadata.ThoughtsTokenCount)
		p.imageOutputTokens = max(p.imageOutputTokens, metadata.ImageOutputTokens())
	}
	if err != nil {
		p.err = err
		return nil
	}
	geminiResp := &v1Resp.Response
	if p.responseID == "" {
		p.responseID = v1Resp.ResponseID
		if p.responseID == "" {
			p.responseID = geminiResp.ResponseID
		}
	}
	if p.streamFailed {
		return nil
	}

	var events []apicompat.AnthropicStreamEvent
	if len(geminiResp.Candidates) > 0 {
		candidate := &geminiResp.Candidates[0]
		if !p.messageStartSent && (geminiCandidateHasContent(candidate) || invalidOutputFinishReasons[candidate.FinishReason] || refusalFinishReasons[candidate.FinishReason]) {
			events = append(events, p.emitMessageStart()...)
		}
		if candidate.Content != nil {
			for _, part := range candidate.Content.Parts {
				events = append(events, p.processPart(&part)...)
			}
		}
		p.captureGrounding(candidate.GroundingMetadata)
		if candidate.FinishReason != "" {
			p.finishReason = candidate.FinishReason
			if candidate.FinishReason == "MALFORMED_FUNCTION_CALL" {
				log.Printf("[Antigravity] MALFORMED_FUNCTION_CALL detected in stream for model %s", p.originalModel)
			}
			if invalidOutputFinishReasons[candidate.FinishReason] && !p.visibleContent {
				events = append(events, p.emitInvalidOutputError(candidate.FinishReason)...)
			}
		}
	}
	if geminiResp.promptBlocked() {
		p.promptBlocked = true
		if !p.messageStartSent {
			events = append(events, p.emitMessageStart()...)
		}
		p.finishReason = geminiResp.PromptFeedback.BlockReason
	}
	if p.err != nil {
		return nil
	}
	return events
}

// Finish 保留原有的 SSE 字节接口；调用方必须检查 Err，不能把 EOF 当作正常终止。
func (p *StreamingProcessor) Finish() ([]byte, *ClaudeUsage) {
	events, usage := p.FinishEvents()
	return p.formatEvents(events), usage
}

// FinishEvents 只在收到 finishReason 且没有错误时输出最终事件，重复调用不再输出。
func (p *StreamingProcessor) FinishEvents() ([]apicompat.AnthropicStreamEvent, *ClaudeUsage) {
	usage := p.Usage()
	if p.finished || p.streamFailed {
		return nil, usage
	}
	p.finished = true
	if p.err != nil {
		return nil, usage
	}
	if p.finishReason == "" {
		p.err = fmt.Errorf("gemini stream ended without finishReason: %w", io.ErrUnexpectedEOF)
		return nil, usage
	}
	if !p.messageStartSent {
		return nil, usage
	}
	events := p.emitFinish(p.finishReason)
	if p.err != nil {
		return nil, usage
	}
	return events, usage
}

// Usage 返回不受后续处理或调用方修改影响的上游用量快照。
func (p *StreamingProcessor) Usage() *ClaudeUsage {
	return &ClaudeUsage{
		InputTokens:          max(p.promptTokens-p.cacheReadTokens, 0),
		OutputTokens:         p.candidateTokens + p.thinkingTokens,
		CacheReadInputTokens: p.cacheReadTokens,
		ImageOutputTokens:    p.imageOutputTokens,
	}
}

// Err 保留首个解析或编码错误；缺失 finishReason 的 EOF 由 FinishEvents 记录。
func (p *StreamingProcessor) Err() error {
	return p.err
}

// MessageStartSent 报告流中是否已发出过 message_start 事件。
func (p *StreamingProcessor) MessageStartSent() bool {
	return p.messageStartSent
}

// HasContent reports whether any substantive text, thinking, or tool calls were emitted.
// Signature-only parts and usage-only frames do not count.
func (p *StreamingProcessor) HasContent() bool {
	return p.hasContent
}

func (p *StreamingProcessor) eventUsage() (apicompat.AnthropicUsage, any) {
	usage := *p.Usage()
	typedUsage := apicompat.AnthropicUsage{
		InputTokens:              usage.InputTokens,
		OutputTokens:             usage.OutputTokens,
		CacheCreationInputTokens: usage.CacheCreationInputTokens,
		CacheReadInputTokens:     usage.CacheReadInputTokens,
		// 与 usageToMap（字节 API / hook 路径）的出现语义一致：只有非零时才出现缓存字段。
		CacheCreationInputTokensPresent: usage.CacheCreationInputTokens > 0,
		CacheReadInputTokensPresent:     usage.CacheReadInputTokens > 0,
	}
	// 只在类型化事件路径（OpenAI 兼容层）带出思考 token 明细；usageMapHook 路径
	// 产出 Claude /v1/messages 线格式，保持原样。
	if p.thinkingTokens > 0 {
		typedUsage.OutputTokensDetails = &apicompat.AnthropicOutputTokensDetails{ThinkingTokens: p.thinkingTokens}
	}
	if p.usageMapHook == nil {
		return typedUsage, usage
	}
	usageMap := usageToMap(usage)
	p.usageMapHook(usageMap)
	data, err := json.Marshal(usageMap)
	if err == nil {
		typedUsage = apicompat.AnthropicUsage{}
		err = json.Unmarshal(data, &typedUsage)
	}
	if err != nil && p.err == nil {
		p.err = fmt.Errorf("encode gemini stream usage: %w", err)
	}
	return typedUsage, usageMap
}

func geminiCandidateHasContent(candidate *GeminiCandidate) bool {
	if candidate.Content != nil {
		for _, part := range candidate.Content.Parts {
			if part.Text != "" || part.Thought || part.ThoughtSignature != "" || part.FunctionCall != nil ||
				(part.InlineData != nil && part.InlineData.Data != "") {
				return true
			}
		}
	}
	return buildGroundingText(candidate.GroundingMetadata) != ""
}

func (p *StreamingProcessor) emitMessageStart() []apicompat.AnthropicStreamEvent {
	responseID := p.responseID
	if responseID == "" {
		responseID = generateAnthropicMsgID()
	}

	usage, wireUsage := p.eventUsage()
	p.startUsage = wireUsage
	p.messageStartSent = true
	return []apicompat.AnthropicStreamEvent{{
		Type: "message_start",
		Message: &apicompat.AnthropicResponse{
			ID:      responseID,
			Type:    "message",
			Role:    "assistant",
			Content: []apicompat.AnthropicContentBlock{},
			Model:   p.originalModel,
			Usage:   usage,
		},
	}}
}

func (p *StreamingProcessor) processPart(part *GeminiPart) []apicompat.AnthropicStreamEvent {
	var events []apicompat.AnthropicStreamEvent
	signature := part.ThoughtSignature
	if part.FunctionCall != nil {
		events = append(events, p.flushTrailingSignature()...)
		return append(events, p.processFunctionCall(part.FunctionCall, signature)...)
	}

	// 独立签名属于尚未关闭的 thinking，不能另建空块而留下原 thinking 无签名；文本已开始后的尾部空签名不建空块。
	if part.Text == "" && !part.Thought && part.InlineData == nil && signature != "" {
		if p.blockType == BlockTypeThinking {
			p.pendingSignature = signature
			return nil
		}
		if !p.dropTextSignatures && !p.visibleContent && p.blockType == BlockTypeNone {
			events = append(events, p.flushTrailingSignature()...)
			p.trailingSignature = signature
			return events
		}
		return nil
	}

	if part.Text != "" || part.Thought {
		if part.Thought {
			events = append(events, p.processThinking(part.Text, signature)...)
		} else {
			if p.dropTextSignatures {
				signature = ""
			}
			events = append(events, p.processText(part.Text, signature)...)
		}
	}
	if part.InlineData != nil && part.InlineData.Data != "" {
		markdownImg := fmt.Sprintf("![image](data:%s;base64,%s)", part.InlineData.MimeType, part.InlineData.Data)
		events = append(events, p.processText(markdownImg, "")...)
	}
	return events
}

func (p *StreamingProcessor) captureGrounding(grounding *GeminiGroundingMetadata) {
	if grounding == nil {
		return
	}
	if len(grounding.WebSearchQueries) > 0 && len(p.webSearchQueries) == 0 {
		p.webSearchQueries = append([]string(nil), grounding.WebSearchQueries...)
	}
	if len(grounding.GroundingChunks) > 0 && len(p.groundingChunks) == 0 {
		p.groundingChunks = append([]GeminiGroundingChunk(nil), grounding.GroundingChunks...)
	}
}

func (p *StreamingProcessor) processThinking(text, signature string) []apicompat.AnthropicStreamEvent {
	events := p.flushTrailingSignature()
	if p.blockType != BlockTypeThinking {
		events = append(events, p.startBlock(BlockTypeThinking, &apicompat.AnthropicContentBlock{Type: "thinking"})...)
	}
	if text != "" {
		p.hasContent = true
		events = append(events, p.emitDelta(&apicompat.AnthropicDelta{Type: "thinking_delta", Thinking: text}))
	}
	if signature != "" {
		p.pendingSignature = signature
	}
	return events
}

func (p *StreamingProcessor) processText(text, signature string) []apicompat.AnthropicStreamEvent {
	if text == "" {
		if signature != "" {
			p.trailingSignature = signature
		}
		return nil
	}
	events := p.flushTrailingSignature()
	if signature != "" {
		p.hasContent = true
		events = append(events, p.startBlock(BlockTypeText, &apicompat.AnthropicContentBlock{Type: "text"})...)
		events = append(events, p.emitDelta(&apicompat.AnthropicDelta{Type: "text_delta", Text: text}))
		events = append(events, p.endBlock()...)
		return append(events, p.emitEmptyThinkingWithSignature(signature)...)
	}
	if p.blockType != BlockTypeText {
		events = append(events, p.startBlock(BlockTypeText, &apicompat.AnthropicContentBlock{Type: "text"})...)
	}
	p.hasContent = true
	return append(events, p.emitDelta(&apicompat.AnthropicDelta{Type: "text_delta", Text: text}))
}

func (p *StreamingProcessor) processFunctionCall(fc *GeminiFunctionCall, signature string) []apicompat.AnthropicStreamEvent {
	var argsJSON []byte
	if fc.Args != nil {
		var err error
		argsJSON, err = json.Marshal(fc.Args)
		if err != nil {
			p.err = fmt.Errorf("marshal gemini function arguments: %w", err)
			return nil
		}
	}
	p.usedTool = true
	p.hasContent = true
	toolID := fc.ID
	if toolID == "" {
		toolID = fmt.Sprintf("%s-%s", fc.Name, generateRandomID())
	}
	toolUse := &apicompat.AnthropicContentBlock{
		Type:      "tool_use",
		ID:        toolID,
		Name:      fc.Name,
		Input:     json.RawMessage(`{}`),
		Signature: signature,
	}
	events := p.startBlock(BlockTypeFunction, toolUse)
	if argsJSON != nil {
		events = append(events, p.emitDelta(&apicompat.AnthropicDelta{
			Type:        "input_json_delta",
			PartialJSON: string(argsJSON),
		}))
	}
	return append(events, p.endBlock()...)
}

func (p *StreamingProcessor) startBlock(blockType BlockType, contentBlock *apicompat.AnthropicContentBlock) []apicompat.AnthropicStreamEvent {
	events := p.endBlock()
	events = append(events, apicompat.AnthropicStreamEvent{
		Type:         "content_block_start",
		Index:        streamBlockIndex(p.blockIndex),
		ContentBlock: contentBlock,
	})
	p.blockType = blockType
	if blockType == BlockTypeText || blockType == BlockTypeFunction {
		p.visibleContent = true
	}
	return events
}

func (p *StreamingProcessor) endBlock() []apicompat.AnthropicStreamEvent {
	if p.blockType == BlockTypeNone {
		return nil
	}
	var events []apicompat.AnthropicStreamEvent
	if p.blockType == BlockTypeThinking && p.pendingSignature != "" {
		events = append(events, p.emitDelta(&apicompat.AnthropicDelta{
			Type:      "signature_delta",
			Signature: p.thinkingSignaturePrefix + p.pendingSignature,
		}))
		p.pendingSignature = ""
	}
	events = append(events, apicompat.AnthropicStreamEvent{
		Type:  "content_block_stop",
		Index: streamBlockIndex(p.blockIndex),
	})
	p.blockIndex++
	p.blockType = BlockTypeNone
	return events
}

func streamBlockIndex(index int) *int {
	return &index
}

func (p *StreamingProcessor) emitDelta(delta *apicompat.AnthropicDelta) apicompat.AnthropicStreamEvent {
	return apicompat.AnthropicStreamEvent{
		Type:  "content_block_delta",
		Index: streamBlockIndex(p.blockIndex),
		Delta: delta,
	}
}

func (p *StreamingProcessor) flushTrailingSignature() []apicompat.AnthropicStreamEvent {
	if p.trailingSignature == "" {
		return nil
	}
	events := p.endBlock()
	events = append(events, p.emitEmptyThinkingWithSignature(p.trailingSignature)...)
	p.trailingSignature = ""
	return events
}

func (p *StreamingProcessor) emitEmptyThinkingWithSignature(signature string) []apicompat.AnthropicStreamEvent {
	events := p.startBlock(BlockTypeThinking, &apicompat.AnthropicContentBlock{Type: "thinking"})
	events = append(events, p.emitDelta(&apicompat.AnthropicDelta{Type: "thinking_delta"}))
	events = append(events, p.emitDelta(&apicompat.AnthropicDelta{
		Type:      "signature_delta",
		Signature: p.thinkingSignaturePrefix + signature,
	}))
	return append(events, p.endBlock()...)
}

func (p *StreamingProcessor) emitInvalidOutputError(finishReason string) []apicompat.AnthropicStreamEvent {
	if p.streamFailed {
		return nil
	}
	p.streamFailed = true
	p.messageStopSent = true
	return []apicompat.AnthropicStreamEvent{{
		Type: "error",
		Error: &apicompat.AnthropicStreamError{
			Type:    "api_error",
			Message: "upstream finished with " + finishReason + " and no content",
		},
	}}
}

func (p *StreamingProcessor) emitFinish(finishReason string) []apicompat.AnthropicStreamEvent {
	if p.streamFailed {
		return nil
	}
	// 模型产出无效且没有输出 text 或 tool_use：发可重试的 error 事件，Claude 客户端会重发请求。
	// 思考块不算：开启思考时，无效调用之前几乎总有思考摘要。
	if invalidOutputFinishReasons[finishReason] && !p.visibleContent {
		return p.emitInvalidOutputError(finishReason)
	}

	events := p.endBlock()
	events = append(events, p.flushTrailingSignature()...)
	if len(p.webSearchQueries) > 0 || len(p.groundingChunks) > 0 {
		groundingText := buildGroundingText(&GeminiGroundingMetadata{
			WebSearchQueries: p.webSearchQueries,
			GroundingChunks:  p.groundingChunks,
		})
		if groundingText != "" {
			events = append(events, p.startBlock(BlockTypeText, &apicompat.AnthropicContentBlock{Type: "text"})...)
			events = append(events, p.emitDelta(&apicompat.AnthropicDelta{Type: "text_delta", Text: groundingText}))
			events = append(events, p.endBlock()...)
		}
	}

	// 确定 stop_reason
	stopReason := claudeStopReason(finishReason, p.usedTool)
	if p.promptBlocked {
		stopReason = "refusal"
	}
	usage, wireUsage := p.eventUsage()
	p.finalUsage = wireUsage
	events = append(events, apicompat.AnthropicStreamEvent{
		Type: "message_delta",
		Delta: &apicompat.AnthropicDelta{
			StopReason: stopReason,
		},
		Usage: &usage,
	})
	if !p.messageStopSent {
		events = append(events, apicompat.AnthropicStreamEvent{Type: "message_stop"})
		p.messageStopSent = true
	}
	return events
}

// 字节接口保留空 text/thinking、null stop_sequence、图片用量和 hook 扩展字段。
func (p *StreamingProcessor) formatEvents(events []apicompat.AnthropicStreamEvent) []byte {
	if len(events) == 0 {
		return nil
	}
	buf, ok := sseEventBufPool.Get().(*bytes.Buffer)
	if !ok || buf == nil {
		buf = new(bytes.Buffer)
	}
	buf.Reset()
	defer func() {
		if buf.Cap() <= 64<<10 {
			sseEventBufPool.Put(buf)
		}
	}()
	for _, event := range events {
		// 高频事件（文本 / 思考 / 签名增量、块起止）直接按 json.Marshal(map) 的键序拼接，
		// 字符串值仍交给 json.Marshal 编码：输出与 map 序列化逐字节一致，省掉 map 与反射分配。
		if appendFastStreamEvent(buf, &event) {
			continue
		}
		data := map[string]any{"type": event.Type}
		if event.Index != nil {
			data["index"] = *event.Index
		}
		switch event.Type {
		case "message_start":
			data["message"] = map[string]any{
				"id":            event.Message.ID,
				"type":          event.Message.Type,
				"role":          event.Message.Role,
				"content":       []any{},
				"model":         event.Message.Model,
				"stop_reason":   nil,
				"stop_sequence": nil,
				"usage":         p.startUsage,
			}
		case "content_block_start":
			block := event.ContentBlock
			content := map[string]any{"type": block.Type}
			switch block.Type {
			case "text":
				content["text"] = block.Text
			case "thinking":
				content["thinking"] = block.Thinking
				// Anthropic 总是携带 signature 键（content_block_start 为 ""），严格客户端缺失会报错。
				content["signature"] = block.Signature
			case "tool_use":
				content["id"] = block.ID
				content["name"] = block.Name
				content["input"] = block.Input
				if block.Signature != "" {
					content["signature"] = block.Signature
				}
			}
			data["content_block"] = content
		case "content_block_delta":
			delta := event.Delta
			content := map[string]any{"type": delta.Type}
			switch delta.Type {
			case "text_delta":
				content["text"] = delta.Text
			case "thinking_delta":
				content["thinking"] = delta.Thinking
			case "signature_delta":
				content["signature"] = delta.Signature
			case "input_json_delta":
				content["partial_json"] = delta.PartialJSON
			}
			data["delta"] = content
		case "message_delta":
			data["delta"] = map[string]any{
				"stop_reason":   event.Delta.StopReason,
				"stop_sequence": nil,
			}
			data["usage"] = p.finalUsage
		case "error":
			if event.Error != nil {
				data["error"] = map[string]any{
					"type":    event.Error.Type,
					"message": event.Error.Message,
				}
			}
		}
		jsonData, err := json.Marshal(data)
		if err != nil {
			if p.err == nil {
				p.err = fmt.Errorf("marshal gemini stream event: %w", err)
			}
			return nil
		}
		_, _ = buf.WriteString("event: ")
		_, _ = buf.WriteString(event.Type)
		_, _ = buf.WriteString("\ndata: ")
		_, _ = buf.Write(jsonData)
		_, _ = buf.WriteString("\n\n")
	}
	out := make([]byte, buf.Len())
	copy(out, buf.Bytes())
	return out
}

// appendFastStreamEvent 为高频事件写出与 formatEvents 的 map 序列化完全相同的 SSE 帧。
// json.Marshal(map) 按键名字典序输出；这里固定使用同样的键序，字符串用 json.Marshal 编码以保持转义一致。
// 返回 false 表示该事件不走快路径（message_start / message_delta / tool_use 等），由调用方按原逻辑序列化。
func appendFastStreamEvent(buf *bytes.Buffer, event *apicompat.AnthropicStreamEvent) bool {
	if event.Index == nil {
		return false
	}
	switch event.Type {
	case "content_block_delta":
		delta := event.Delta
		if delta == nil {
			return false
		}
		var key, value string
		switch delta.Type {
		case "text_delta":
			key, value = "text", delta.Text
		case "thinking_delta":
			key, value = "thinking", delta.Thinking
		case "signature_delta":
			key, value = "signature", delta.Signature
		case "input_json_delta":
			key, value = "partial_json", delta.PartialJSON
		default:
			return false
		}
		writeStreamEventHeader(buf, event.Type)
		_, _ = buf.WriteString(`{"delta":{"`)
		_, _ = buf.WriteString(key)
		_, _ = buf.WriteString(`":`)
		writeJSONString(buf, value)
		_, _ = buf.WriteString(`,"type":`)
		writeJSONString(buf, delta.Type)
		_, _ = buf.WriteString(`},"index":`)
		_, _ = buf.WriteString(strconv.Itoa(*event.Index))
		_, _ = buf.WriteString(`,"type":"content_block_delta"}`)
		_, _ = buf.WriteString("\n\n")
		return true
	case "content_block_stop":
		writeStreamEventHeader(buf, event.Type)
		_, _ = buf.WriteString(`{"index":`)
		_, _ = buf.WriteString(strconv.Itoa(*event.Index))
		_, _ = buf.WriteString(`,"type":"content_block_stop"}`)
		_, _ = buf.WriteString("\n\n")
		return true
	case "content_block_start":
		block := event.ContentBlock
		if block == nil {
			return false
		}
		switch block.Type {
		case "text":
			writeStreamEventHeader(buf, event.Type)
			_, _ = buf.WriteString(`{"content_block":{"text":`)
			writeJSONString(buf, block.Text)
			_, _ = buf.WriteString(`,"type":"text"},"index":`)
		case "thinking":
			writeStreamEventHeader(buf, event.Type)
			_, _ = buf.WriteString(`{"content_block":{"signature":`)
			writeJSONString(buf, block.Signature)
			_, _ = buf.WriteString(`,"thinking":`)
			writeJSONString(buf, block.Thinking)
			_, _ = buf.WriteString(`,"type":"thinking"},"index":`)
		default:
			return false
		}
		_, _ = buf.WriteString(strconv.Itoa(*event.Index))
		_, _ = buf.WriteString(`,"type":"content_block_start"}`)
		_, _ = buf.WriteString("\n\n")
		return true
	}
	return false
}

func writeStreamEventHeader(buf *bytes.Buffer, eventType string) {
	_, _ = buf.WriteString("event: ")
	_, _ = buf.WriteString(eventType)
	_, _ = buf.WriteString("\ndata: ")
}

// writeJSONString 用 json.Marshal 编码字符串（与 map 序列化里的字符串值同一编码器，转义完全一致）。
func writeJSONString(buf *bytes.Buffer, s string) {
	encoded, err := json.Marshal(s)
	if err != nil {
		// 字符串编码不会失败；保守起见退回空串字面量，调用方不会走到这里。
		_, _ = buf.WriteString(`""`)
		return
	}
	_, _ = buf.Write(encoded)
}
