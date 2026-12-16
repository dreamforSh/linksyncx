package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpsServiceAntigravityHistoricalEndpoints(t *testing.T) {
	const wire = "/v1internal:streamGenerateContent"
	for _, tc := range []struct {
		name, platform, inbound, upstream, model, mapped, want string
	}{
		{"responses", PlatformAntigravity, "/v1/responses", wire, "gemini-4-carbon", "", "/v1beta/models"},
		{"chat", PlatformAntigravity, "/v1/chat/completions", wire, "gemini-alias", "claude-sonnet-4-6", "/v1/messages"},
		{"messages", PlatformAntigravity, "/v1/messages", wire, "claude-alias", "models/gemini-4-carbon", "/v1beta/models"},
		{"gemini", PlatformAntigravity, "/v1beta/models", wire, "gemini-4-carbon", "", "/v1beta/models"},
		{"native", PlatformAntigravity, "/v1internal:generateContent", wire, "gemini-4-carbon", "", wire},
		{"preserve explicit", PlatformAntigravity, "/v1/responses", "/v1/messages", "gemini-alias", "", "/v1/messages"},
		{"suppressed", PlatformAntigravity, "/v1/responses", "", "gemini-4-carbon", "", ""},
		{"other platform", PlatformGemini, "/v1/responses", wire, "gemini-4-carbon", "", wire},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := OpsErrorLog{
				Platform: tc.platform, InboundEndpoint: tc.inbound, UpstreamEndpoint: tc.upstream,
				Model: tc.model, UpstreamModel: tc.mapped,
			}
			repo := &opsRepoMock{
				ListErrorLogsFn: func(context.Context, *OpsErrorLogFilter) (*OpsErrorLogList, error) {
					entry := row
					return &OpsErrorLogList{Errors: []*OpsErrorLog{&entry}}, nil
				},
				GetErrorLogByIDFn: func(context.Context, int64) (*OpsErrorLogDetail, error) {
					return &OpsErrorLogDetail{OpsErrorLog: row}, nil
				},
			}
			s := NewOpsService(repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			list, err := s.GetErrorLogs(context.Background(), &OpsErrorLogFilter{})
			require.NoError(t, err)
			require.Len(t, list.Errors, 1)
			require.Equal(t, tc.want, list.Errors[0].UpstreamEndpoint)
			require.Equal(t, tc.inbound, list.Errors[0].InboundEndpoint)
			detail, err := s.GetErrorLogByID(context.Background(), 1)
			require.NoError(t, err)
			require.Equal(t, *list.Errors[0], detail.OpsErrorLog)
		})
	}
}
