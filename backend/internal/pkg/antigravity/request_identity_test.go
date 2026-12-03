//go:build unit

package antigravity

import (
	"regexp"
	"strconv"
	"testing"
	"time"
)

var agentRequestIDPattern = regexp.MustCompile(`^agent/[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}/\d{13}/[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}/\d+$`)

func TestBuildAgentRequestIDMatchesHubShape(t *testing.T) {
	now := time.UnixMilli(1796271868745)
	first := BuildAgentRequestID("7604517183196517753\x00Say hi", 1, now)
	if !agentRequestIDPattern.MatchString(first) {
		t.Fatalf("requestId %q does not match the 2.37.0 Hub shape", first)
	}
	second := BuildAgentRequestID("7604517183196517753\x00Say hi", 2, now.Add(time.Second))
	// 同一对话：cascade / trajectory 不变，步号 1 → 3，时间戳前进。
	if first[:len("agent/")+36] != second[:len("agent/")+36] {
		t.Fatalf("cascade id must stay stable within a conversation: %q vs %q", first, second)
	}
	if first[len(first)-2:] != "/1" || second[len(second)-2:] != "/3" {
		t.Fatalf("step index must be 1 then 3: %q, %q", first, second)
	}
	other := BuildAgentRequestID("7604517183196517753\x00another conversation", 1, now)
	if other[:len("agent/")+36] == first[:len("agent/")+36] {
		t.Fatal("different conversations must not share a cascade id")
	}
}

func TestHubUserAgentShape(t *testing.T) {
	got := formatAntigravityUserAgent("2.37.0", "darwin", "arm64")
	if got != "antigravity/hub/2.37.0 (aidev_client; os_type=darwin; arch=arm64; cl=1033035865)" {
		t.Fatalf("unexpected hub user agent: %q", got)
	}
}

func TestSessionIDIsSignedInt64(t *testing.T) {
	negative, positive := false, false
	for i := 0; i < 64; i++ {
		id := hashToAntigravitySessionID("seed-" + strconv.Itoa(i))
		n, err := strconv.ParseInt(id, 10, 64)
		if err != nil || n == 0 {
			t.Fatalf("sessionId %q is not a non-zero int64", id)
		}
		if !isCanonicalAntigravitySessionID(id) {
			t.Fatalf("sessionId %q must be canonical", id)
		}
		negative = negative || n < 0
		positive = positive || n > 0
	}
	if !negative || !positive {
		t.Fatal("2.37.0 Hub session ids span both signs; the derived ids should too")
	}
	for _, bad := range []string{"", "-", "0", "-0123", "abc", "12345678901234567890"} {
		if isCanonicalAntigravitySessionID(bad) {
			t.Fatalf("%q must not be canonical", bad)
		}
	}
}

func TestModelEnumsShareAcrossInstances(t *testing.T) {
	MergeModelEnums(map[string]string{"gemini-shared-test": "MODEL_PLACEHOLDER_M999", "bad": "not-an-enum"})
	if got := ModelEnumFor("gemini-shared-test"); got != "MODEL_PLACEHOLDER_M999" {
		t.Fatalf("merged enum not visible: %q", got)
	}
	if got := ModelEnumFor("bad"); got != "" {
		t.Fatalf("non-enum values must be ignored, got %q", got)
	}
	if snap := ModelEnumSnapshot(); snap["gemini-shared-test"] != "MODEL_PLACEHOLDER_M999" {
		t.Fatalf("snapshot missing merged enum: %v", snap)
	}
}

func TestBuildAgentRequestIdentityTrajectorySourceByProfile(t *testing.T) {
	RecordModelEnums(&FetchAvailableModelsResponse{Models: map[string]ModelInfo{"gemini-3-flash": {Model: "MODEL_PLACEHOLDER_M18"}}})
	now := time.UnixMilli(1796287135759)
	for profile, want := range map[string]string{
		"":               "CORTEX_TRAJECTORY_SOURCE_CLI",
		ClientProfileCLI: "CORTEX_TRAJECTORY_SOURCE_CLI",
		ClientProfileApp: "CORTEX_TRAJECTORY_SOURCE_INTERACTIVE_CASCADE",
	} {
		got := BuildAgentRequestIdentity("k\x00Say hi", 1, "gemini-3-flash", profile, now)
		if got.Labels["trajectory_source"] != want {
			t.Fatalf("profile %q trajectory_source = %q, want %q", profile, got.Labels["trajectory_source"], want)
		}
		// agy 1.5.23 实抓的 labels 字段集（首轮）。
		for _, key := range []string{"cascade_id", "last_step_index", "model_enum", "request_id", "root_cascade_id", "trajectory_id", "used_claude", "used_claude_conservative", "used_non_gemini_model"} {
			if _, ok := got.Labels[key]; !ok {
				t.Fatalf("profile %q labels missing %s: %+v", profile, key, got.Labels)
			}
		}
		if len(got.Labels) != 10 {
			t.Fatalf("first-turn labels must have exactly 10 keys, got %d", len(got.Labels))
		}
	}
}
