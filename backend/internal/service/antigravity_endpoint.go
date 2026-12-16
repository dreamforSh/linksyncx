package service

import "strings"

// Canonical generation endpoints shared by the gateway and the log readers.
const (
	EndpointMessages                   = "/v1/messages"
	EndpointChatCompletions            = "/v1/chat/completions"
	EndpointResponses                  = "/v1/responses"
	EndpointResponsesCompact           = "/v1/responses/compact"
	EndpointGeminiModels               = "/v1beta/models"
	EndpointAntigravityGenerateContent = "/v1internal:streamGenerateContent"
)

// AntigravityModelEndpoint takes a final model ID, never an alias to remap.
func AntigravityModelEndpoint(model string) string {
	switch AntigravityTextProtocol(model) {
	case PlatformGemini:
		return EndpointGeminiModels
	case PlatformAnthropic:
		return EndpointMessages
	}
	return ""
}

// AntigravityRequestEndpoint identifies the model protocol even when an
// attempt fails before forwarding. Only native clients use the wire endpoint.
func AntigravityRequestEndpoint(inbound string, models ...string) string {
	switch inbound {
	case EndpointResponses, EndpointResponsesCompact, EndpointChatCompletions, EndpointMessages, EndpointGeminiModels:
		if endpoint := AntigravityModelEndpoint(firstNonEmpty(models...)); endpoint != "" {
			return endpoint
		}
		return EndpointGeminiModels
	default:
		if strings.HasPrefix(inbound, "/v1internal:") {
			return EndpointAntigravityGenerateContent
		}
		return inbound
	}
}

// Older logs sometimes stored the OAuth transport instead of the selected
// protocol. Leave native calls, unrelated operations and explicit routes alone.
func antigravityLogEndpoint(inbound, upstream string, models ...string) string {
	if upstream == EndpointAntigravityGenerateContent {
		switch endpoint := AntigravityRequestEndpoint(inbound, models...); endpoint {
		case EndpointGeminiModels, EndpointMessages:
			return endpoint
		}
	}
	return upstream
}

func (l *OpsErrorLog) normalizeAntigravityEndpoint() {
	if l != nil && l.Platform == PlatformAntigravity {
		l.UpstreamEndpoint = antigravityLogEndpoint(l.InboundEndpoint, l.UpstreamEndpoint, l.UpstreamModel, l.RequestedModel, l.Model)
	}
}

// AdminUpstreamEndpoint keeps historical usage rows intact. Accounts may
// have been removed since the request was billed.
func (l *UsageLog) AdminUpstreamEndpoint() *string {
	if l.UpstreamEndpoint == nil || *l.UpstreamEndpoint != EndpointAntigravityGenerateContent ||
		(l.Account != nil && l.Account.Platform != "" && l.Account.Platform != PlatformAntigravity) {
		return l.UpstreamEndpoint
	}
	endpoint := antigravityLogEndpoint(derefString(l.InboundEndpoint), *l.UpstreamEndpoint, derefString(l.UpstreamModel), l.RequestedModel, l.Model)
	return &endpoint
}
