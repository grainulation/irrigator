package runops

import (
	"strings"
	"testing"

	"github.com/grainulation/irrigator/internal/model"
)

func TestUnqualifiedSizeNoteLabelsLargeGraphsAndNeverRefuses(t *testing.T) {
	if got := unqualifiedSizeNote(model.QualifiedGraphTasks); got != "" {
		t.Fatalf("a qualified size was labelled: %q", got)
	}
	got := unqualifiedSizeNote(model.QualifiedGraphTasks + 1)
	if !strings.Contains(got, "untested") || !strings.Contains(got, "10001") {
		t.Fatalf("a graph above the qualified size was not labelled: %q", got)
	}
}
