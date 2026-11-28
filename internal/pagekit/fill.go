package pagekit

import (
	"regexp"
	"strings"
)

// fillMark is a part of a page file to fill in: @@name@@, a name of the
// parts given to Fill.
var fillMark = regexp.MustCompile(`@@([A-Za-z0-9_.]+)@@`)

// Fill is a page file with each @@name@@ in it replaced by the part of that
// name: the pages' shared style, icon and scripts, written once in Go and
// put where the page's HTML, which is a file of its own, places them. A
// name parts does not have panics, as a page the binary was built with does
// not change, and its first use is at the start.
func Fill(page string, parts map[string]string) string {
	return fillMark.ReplaceAllStringFunc(page, func(mark string) string {
		name := strings.Trim(mark, "@")
		part, ok := parts[name]
		if !ok {
			panic("pagekit: the page places @@" + name + "@@, which is no part given")
		}
		return part
	})
}
