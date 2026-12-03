package service

import (
	"bytes"
	"context"
	"fmt"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/geminicli"
)

// newGeminiCodeAssistRequest 构造 Code Assist v1internal 生成请求，出站形态对齐官方 gemini-cli：
// 请求体为 {model, project, user_prompt_id, request{…, session_id}}（内层字段按官方顺序、值按原字节搬运），
// 请求头为账号设备派生的 UA / x-goog-api-client / Accept / Accept-Encoding。
func newGeminiCodeAssistRequest(ctx context.Context, account *Account, fullURL, accessToken, model, projectID string, inner []byte, stream bool) (*http.Request, error) {
	identity := geminicli.BuildCodeAssistIdentity(geminiCodeAssistIdentitySeed(account), inner)
	wrapped, err := geminicli.WrapGenerateContentRequest(model, projectID, identity, inner)
	if err != nil {
		return nil, fmt.Errorf("failed to parse gemini request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, bytes.NewReader(wrapped))
	if err != nil {
		return nil, err
	}
	geminicli.ApplyHeaders(req.Header, model, account.GeminiCLIDevice(), stream)
	req.Header.Set("Authorization", "Bearer "+accessToken)
	return req, nil
}
