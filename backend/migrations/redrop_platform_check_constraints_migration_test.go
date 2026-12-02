package migrations

import (
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The fork platform migrations (255/259/260) re-add the platform CHECK constraints and
// sort after upstream's 242 drop, so 263 must run after all of them and drop them again.
func TestRedropPlatformCheckConstraintsMigration(t *testing.T) {
	const name = "263_redrop_platform_check_constraints.sql"
	content, err := FS.ReadFile(name)
	require.NoError(t, err)

	sql := strings.Join(strings.Fields(string(content)), " ")
	require.Contains(t, sql, "ALTER TABLE user_platform_quotas DROP CONSTRAINT IF EXISTS user_platform_quotas_platform_check;")
	require.Contains(t, sql, "ALTER TABLE composite_model_routes DROP CONSTRAINT IF EXISTS composite_model_routes_target_platform_check;")
	require.NotContains(t, sql, "ADD CONSTRAINT")

	entries, err := FS.ReadDir(".")
	require.NoError(t, err)
	var files []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".sql") {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)
	idx := sort.SearchStrings(files, name)
	require.Less(t, idx, len(files))
	for _, f := range files[idx+1:] {
		body, err := FS.ReadFile(f)
		require.NoError(t, err)
		flat := strings.Join(strings.Fields(string(body)), " ")
		require.NotContains(t, flat, "ADD CONSTRAINT user_platform_quotas_platform_check", f)
		require.NotContains(t, flat, "ADD CONSTRAINT composite_model_routes_target_platform_check", f)
	}
	for _, f := range []string{"255_perplexity_platform.sql", "259_codebuddy_platform.sql", "260_command_code_platform.sql", "242_drop_platform_check_constraints.sql"} {
		require.Less(t, f, name)
	}
}
