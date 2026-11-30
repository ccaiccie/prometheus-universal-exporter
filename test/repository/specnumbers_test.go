package repository

import (
	"regexp"
	"strings"
	"testing"
)

// specSectionHeading is a numbered heading of a specification, such as
// "## 42.6a Logging in to a target", with the number it gives.
var specSectionHeading = regexp.MustCompile(`(?m)^#+\s+(\d+(?:\.\d+)*[a-z]?)[\s.]`)

// specSections are a specification's sections by number, each with its text
// up to the next numbered heading.
func specSections(t *testing.T, page string) map[string]string {
	t.Helper()
	text := read(t, page)
	sections := map[string]string{}
	matches := specSectionHeading.FindAllStringSubmatchIndex(text, -1)
	for i, m := range matches {
		end := len(text)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		sections[text[m[2]:m[3]]] += text[m[1]:end]
	}
	return sections
}

// The exporter's and the chart's specifications keep the numbers the one
// specification had, so a number names one requirement wherever it is
// cited: a number both use is a section split in two, each half linking the
// other, and a bare § N, without the other document's name or an RFC's
// before it, is a section of the document it is written in. The chart's
// shutdown section was once a 42.6a of its own beside the exporter's
// 42.6a, logging in to a target, and the chart cited the allocator's peers
// as a § 42.1 it has not.
func TestTheSpecificationsNumbersNameOneSectionEach(t *testing.T) {
	const exporter, chart = "docs/SPECIFICATION-EXPORTER.md", "docs/SPECIFICATION-CHART.md"
	sections := map[string]map[string]string{exporter: specSections(t, exporter), chart: specSections(t, chart)}
	if len(sections[exporter]) < 100 || len(sections[chart]) < 20 {
		t.Fatalf("%d and %d numbered sections found; the heading pattern has stopped matching", len(sections[exporter]), len(sections[chart]))
	}
	other := map[string]string{exporter: chart, chart: exporter}
	for number, text := range sections[exporter] {
		chartText, shared := sections[chart][number]
		if !shared {
			continue
		}
		if !strings.Contains(text, "SPECIFICATION-CHART.md") || !strings.Contains(chartText, "SPECIFICATION-EXPORTER.md") {
			t.Errorf("§ %s is a section of both specifications, and is to be one section split in two, each half linking the other's document", number)
		}
	}
	citation := regexp.MustCompile(`§ ?(\d+(?:\.\d+)*[a-z]?)\b`)
	for page, own := range sections {
		// From the first numbered section on: the opening note names the
		// other document's numbers as examples.
		text := read(t, page)
		first := specSectionHeading.FindStringIndex(text)
		flat := strings.Join(strings.Fields(text[first[0]:]), " ")
		for _, m := range citation.FindAllStringSubmatchIndex(flat, -1) {
			before := flat[max(0, m[0]-40):m[0]]
			if strings.Contains(before[max(0, len(before)-25):], "RFC") || strings.Contains(before, strings.TrimPrefix(other[page], "docs/")) || strings.Contains(before, ".md") {
				continue
			}
			// Or after it: "§ 5.0 of the exporter's specification".
			if number := flat[m[2]:m[3]]; own[number] == "" && !strings.HasPrefix(flat[m[1]:], " of the exporter") {
				t.Errorf("%s cites § %s, which is no section of it: %q", page, number, flat[max(0, m[0]-60):min(len(flat), m[1]+20)])
			}
		}
	}
}
