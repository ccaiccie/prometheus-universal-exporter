package repository

import (
	"strings"
	"testing"
)

// The helpers of the tests that load and run the examples of a page.

// codeBlocks returns the fenced blocks of text in the given language.
func codeBlocks(language, text string) []string {
	var blocks []string
	for _, part := range strings.Split(text, "```"+language+"\n")[1:] {
		block, _, _ := strings.Cut(part, "```")
		blocks = append(blocks, block)
	}
	return blocks
}

// docBlocks returns the fenced blocks of a page in the given language, its
// parts' too for a page kept in parts.
func docBlocks(t *testing.T, path, language string) []string {
	t.Helper()
	return codeBlocks(language, docText(t, path))
}
