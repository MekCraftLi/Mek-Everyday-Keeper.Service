package journal

import "testing"

func TestExtractLinksNormalizesAndDeduplicates(t *testing.T) {
	md := `
Today I debugged DXGI capture:
![shot](keeper://screenshot/01JASSET0001)
Duplicate ref: keeper://asset/01JASSET0001.
During session keeper://session/01JSESS0001 and event keeper://event/01JEV0001 in keeper://app/Code.exe.
`
	links := ExtractLinks("journal", "01JJOURNAL01", md)
	if len(links) != 4 {
		t.Fatalf("expected 4 unique links, got %d: %+v", len(links), links)
	}
	want := map[string]bool{
		"asset:01JASSET0001":       true,
		"session:01JSESS0001":      true,
		"window_event:01JEV0001":   true,
		"app:Code.exe":             true,
	}
	for _, l := range links {
		if l.SourceType != "journal" || l.SourceID != "01JJOURNAL01" {
			t.Fatalf("wrong source: %+v", l)
		}
		key := l.TargetType + ":" + l.TargetID
		if !want[key] {
			t.Fatalf("unexpected link %s", key)
		}
	}
}
