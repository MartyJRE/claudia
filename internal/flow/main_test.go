package flow

import (
	"os"
	"testing"
)

// Tests must not ask glab for its host or read the real config.
func TestMain(m *testing.M) {
	os.Setenv("CLAUDIA_GITLAB_HOST", "gitlab.example.com")
	os.Exit(m.Run())
}
