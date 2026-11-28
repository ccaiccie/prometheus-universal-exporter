package pagekit

import "testing"

// Fill puts each part where the page places it, as often as it does, and
// refuses a mark of no part.
func TestFillPlacesEachPart(t *testing.T) {
	if got := Fill("<style>@@Style@@</style>@@x.Y@@@@x.Y@@", map[string]string{"Style": "a{}", "x.Y": "!", "unused": "?"}); got != "<style>a{}</style>!!" {
		t.Errorf("got %q", got)
	}
	defer func() {
		if recover() == nil {
			t.Error("a mark of no part did not panic")
		}
	}()
	Fill("@@A@@", nil)
}
