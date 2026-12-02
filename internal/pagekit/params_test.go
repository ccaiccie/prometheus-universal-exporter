package pagekit

import (
	"net/url"
	"slices"
	"testing"
)

// A form sends the page's other parameters again, those of its own left
// out, in name order, a parameter given twice twice.
func TestOtherParamsAreThePagesOthers(t *testing.T) {
	query, _ := url.ParseQuery("rule=x&refresh=30s&endpoint=a:1&filter=web&filter=db&format=fragment")
	got := OtherParams(query, "rule", "endpoint", "format")
	want := []Param{{"filter", "web"}, {"filter", "db"}, {"refresh", "30s"}}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := OtherParams(url.Values{}, "rule"); got != nil {
		t.Errorf("an empty query gave %v", got)
	}
}
