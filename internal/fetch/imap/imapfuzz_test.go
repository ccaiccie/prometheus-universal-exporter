package imap

import (
	"strings"
	"testing"
)

// FuzzIMAPReadersReadAnyLine holds the readers of IMAP responses to any
// line: they read it or pass it over, never panicking, and a mailbox's name
// written as a command writes it reads back as itself
// (go test -run=^$ -fuzz=FuzzIMAPReadersReadAnyLine ./internal/fetch/imap).
func FuzzIMAPReadersReadAnyLine(f *testing.F) {
	for _, seed := range []string{
		`LIST (\HasNoChildren) "/" "Archive/&AMQ-t&AOk-"`, `STATUS INBOX (MESSAGES 3 UNSEEN 1 SIZE 10)`,
		`QUOTA "" (STORAGE 10 100 MESSAGE 1 2)`, `SEARCH 1 2 3`, `CAPABILITY IMAP4rev1 AUTH=PLAIN`, "Bücher & Co\x01",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, line string) {
		imapTokens(line)
		imapListed(line)
		imapQuotas([]string{line})
		imapSearchCount([]string{line})
		imapStatus(&imapMailbox{}, []string{line})
		imapCapabilities([]string{line})
		imapDecodeName(line)
		if name := strings.ToValidUTF8(line, "�"); imapDecodeName(imapEncodeName(name)) != name {
			t.Fatalf("%q is written %q, which reads %q", name, imapEncodeName(name), imapDecodeName(imapEncodeName(name)))
		}
	})
}
