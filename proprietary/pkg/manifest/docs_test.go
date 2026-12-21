// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package manifest

import (
	"os"
	"strings"
	"testing"
)

// TestDocumentationExamples checks that every manifest example in the user
// guide is valid.
func TestDocumentationExamples(t *testing.T) {
	guide, err := os.ReadFile("../../docs/running-projects.md")
	if err != nil {
		t.Fatal(err)
	}
	// Git may check the guide out with CRLF line endings (on Windows).
	text := strings.ReplaceAll(string(guide), "\r\n", "\n")
	blocks := strings.Split(text, "```yaml\n")[1:]
	checked := 0
	for _, block := range blocks {
		example := block[:strings.Index(block, "```")]
		if !strings.HasPrefix(example, "version:") {
			continue
		}
		checked++
		if _, err := Parse([]byte(example)); err != nil {
			t.Errorf("example isn't valid: %v\n%s", err, example)
		}
	}
	if checked < 2 {
		t.Errorf("found %d examples; the guide should have at least 2", checked)
	}
}
