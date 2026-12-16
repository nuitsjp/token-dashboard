package notifications

import (
	"strings"
	"testing"
)

func TestToastSound(t *testing.T) {
	for _, silent := range []bool{true, false} {
		xml := toastXML("test.app", Event{Title: "A&B", Body: "weekly", Silent: silent})
		if !strings.Contains(xml, "A&amp;B") || strings.Contains(xml, "<audio silent=\"true\"/>") != silent {
			t.Fatal(xml)
		}
	}
}
