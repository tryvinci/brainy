package memory

import (
	"os"
	"testing"
)

// TestMain clears the server-default switches so the suite tests the built-in
// defaults no matter what the developer's shell or .env exports. Tests that
// need a mode set it themselves with t.Setenv.
func TestMain(m *testing.M) {
	for _, key := range []string{
		"BRAINY_SEARCH_MODE",
		"BRAINY_RECALL_MODE",
		"BRAINY_READER_MODEL",
		"BRAINY_READER_BASE_URL",
		"BRAINY_READER_API_KEY",
		"BRAINY_READER_REASONING_EFFORT",
	} {
		_ = os.Unsetenv(key)
	}
	os.Exit(m.Run())
}
