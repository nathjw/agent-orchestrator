package agentlaunch

import (
	"strings"
	"testing"
)

func TestConfigEnvTransportBoundary(t *testing.T) {
	const key = "OPENCODE_CONFIG_CONTENT"
	value := strings.Repeat("x", 128*1024-len(key)-2)
	if err := ValidateConfigEnv(key, value); err != nil {
		t.Fatal(err)
	}
	if err := ValidateConfigEnv(key, value+"x"); err == nil {
		t.Fatal("environment key/terminator were not included in limit")
	}
}
