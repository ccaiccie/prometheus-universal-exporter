package repository

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Each request type but http has its section of spec § 5.1 on its own page,
// docs/<TYPE>.md, as the page's last section, Specification, so that a change
// to one type is a change to one page: every type of the tree has one, each
// opens as the others do, § 5.1's list links them all in order, and no
// type's section has come back into the exporter's specification, nor a
// document of its own.
func TestEveryRequestTypeHasASpecificationOnItsPage(t *testing.T) {
	var types []string
	for _, typ := range treeRequestTypes(t) {
		if typ != "http" {
			types = append(types, typ)
		}
	}
	slices.Sort(types)

	exporter := docText(t, "docs/SPECIFICATION-EXPORTER.md")
	opening, _, _ := strings.Cut(exporter, "\n## 1. ")
	_, list, ok := strings.Cut(exporter, "\n#### The other request types\n")
	if !ok {
		t.Fatal("spec § 5.1 has no \"The other request types\"; it has moved")
	}
	list, _, _ = strings.Cut(list, "\n#")
	var listed []string
	for _, m := range regexp.MustCompile("(?m)^- \\[`([a-z0-9]+)`\\]\\(([A-Z0-9]+)\\.md#specification\\)$").FindAllStringSubmatch(list, -1) {
		if m[2] != strings.ToUpper(m[1]) {
			t.Errorf("§ 5.1 links %s to %s.md", m[1], m[2])
		}
		listed = append(listed, m[1])
	}
	if !slices.Equal(listed, types) {
		t.Errorf("§ 5.1's list of the types' specifications is %v, not %v", listed, types)
	}

	for _, typ := range types {
		NAME := strings.ToUpper(typ)
		path := "docs/" + NAME + ".md"
		if _, err := os.Stat("docs/SPECIFICATION-" + NAME + ".md"); err == nil {
			t.Errorf("docs/SPECIFICATION-%s.md is back; the type's specification is the last section of %s", NAME, path)
		}
		_, spec, ok := strings.Cut(read(t, path), "\n## Specification\n")
		if !ok {
			t.Errorf("%s has no section \"## Specification\"", path)
			continue
		}
		if !strings.HasPrefix(spec, "\nThis is the `"+typ+"` request type's section of § 5.1 of the [exporter\nspecification](SPECIFICATION-EXPORTER.md), on the type's own page,") {
			t.Errorf("%s's Specification does not open as the types' specifications do", path)
		}
		if strings.Contains(spec, "\n## ") {
			t.Errorf("%s has a section after its Specification, which is its last", path)
		}
		// A numbered section a type's specification took with it, as § 9a
		// and § 5.1a, is one a reference may name: the exporter's opening
		// says where it went.
		for _, m := range regexp.MustCompile(`(?m)^#+ ([0-9]+(?:\.[0-9]+)*[a-z]?)\.? `).FindAllStringSubmatch(spec, -1) {
			if !strings.Contains(opening, "§ "+m[1]+",") {
				t.Errorf("%s holds § %s, which the exporter's specification does not say it moved to", path, m[1])
			}
		}
		if strings.Contains(exporter, "\n#### `"+typ+"`\n") {
			t.Errorf("the exporter's specification has a section of `%s` again; it belongs in %s", typ, path)
		}
	}
	if !strings.Contains(exporter, "\n#### `http`\n") {
		t.Error("the exporter's specification has no section of `http`, which stays in it")
	}
}
