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

func TestUpdateToastOnlyOpensReview(t *testing.T) {
	xml := toastXML("test.app", Event{Kind: "update_ready", Body: "v2.0.0"})
	if !strings.Contains(xml, `launch="test.app.updates:review"`) ||
		!strings.Contains(xml, `content="Review updates" activationType="protocol" arguments="test.app.updates:review"`) ||
		strings.Count(xml, "<action ") != 1 {
		t.Fatal(xml)
	}
	if strings.Contains(toastXML("test.app", Event{Kind: "usage"}), "activationType") {
		t.Fatal("usage notification opens update review")
	}
}
