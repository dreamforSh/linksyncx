package geminicli

import (
	"bytes"
	"encoding/json"
)

// LoadCodeAssistRequest 与官方 gemini-cli setupUser 的 loadCodeAssist 请求同形：
// 未指定 GCP 项目时只有 metadata；指定项目时为 {cloudaicompanionProject, metadata{..., duetProject}}。
type LoadCodeAssistRequest struct {
	CloudAICompanionProject string                 `json:"cloudaicompanionProject,omitempty"`
	Metadata                LoadCodeAssistMetadata `json:"metadata"`
}

type LoadCodeAssistMetadata struct {
	IDEType     string `json:"ideType"`
	Platform    string `json:"platform"`
	PluginType  string `json:"pluginType"`
	DuetProject string `json:"duetProject,omitempty"`
}

// CoreClientMetadata 返回官方 gemini-cli 的 coreClientMetadata（ideType / platform 均为 UNSPECIFIED）；
// project 非空时附带 duetProject。
func CoreClientMetadata(project string) LoadCodeAssistMetadata {
	return LoadCodeAssistMetadata{
		IDEType:     "IDE_UNSPECIFIED",
		Platform:    "PLATFORM_UNSPECIFIED",
		PluginType:  "GEMINI",
		DuetProject: project,
	}
}

type TierInfo struct {
	ID string `json:"id"`
}

// UnmarshalJSON supports both legacy string tiers and object tiers.
func (t *TierInfo) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || string(data) == "null" {
		return nil
	}
	if data[0] == '"' {
		var id string
		if err := json.Unmarshal(data, &id); err != nil {
			return err
		}
		t.ID = id
		return nil
	}
	type alias TierInfo
	var decoded alias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*t = TierInfo(decoded)
	return nil
}

type LoadCodeAssistResponse struct {
	CurrentTier             *TierInfo     `json:"currentTier,omitempty"`
	PaidTier                *TierInfo     `json:"paidTier,omitempty"`
	CloudAICompanionProject string        `json:"cloudaicompanionProject,omitempty"`
	AllowedTiers            []AllowedTier `json:"allowedTiers,omitempty"`
}

// GetTier extracts tier ID, prioritizing paidTier over currentTier
func (r *LoadCodeAssistResponse) GetTier() string {
	if r.PaidTier != nil && r.PaidTier.ID != "" {
		return r.PaidTier.ID
	}
	if r.CurrentTier != nil {
		return r.CurrentTier.ID
	}
	return ""
}

type AllowedTier struct {
	ID        string `json:"id"`
	IsDefault bool   `json:"isDefault,omitempty"`
}

// OnboardUserRequest 与官方同形：free-tier 不带 cloudaicompanionProject，其余 tier 带项目与 duetProject。
type OnboardUserRequest struct {
	TierID                  string                 `json:"tierId"`
	CloudAICompanionProject string                 `json:"cloudaicompanionProject,omitempty"`
	Metadata                LoadCodeAssistMetadata `json:"metadata"`
}

type OnboardUserResponse struct {
	Done     bool                   `json:"done"`
	Response *OnboardUserResultData `json:"response,omitempty"`
	Name     string                 `json:"name,omitempty"`
}

type OnboardUserResultData struct {
	CloudAICompanionProject any `json:"cloudaicompanionProject,omitempty"`
}
