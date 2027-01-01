package edge

import (
	"os"
	"strings"
	"testing"
)

func readFileForTest(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func containsStr(s, sub string) bool { return strings.Contains(s, sub) }
