package po

import (
	"errors"
	"strings"
	"testing"
)

const doorsFile = `---
area: doors-of-durin
mission: >-
  Own the success of secret and key management at MGT Insurance.
repos:
  - MGT-Insurance/doors-of-durin
---

Prose after the front matter.
--------
a later divider-looking line stays in the file.
`

func doorsMail(file string) string {
	return "kind: po-charter\n" +
		"po: po-doors-of-durin\n" +
		"area: doors-of-durin\n" +
		"charter: users/eric.lloyd/po-charters/doors-of-durin.md\n" +
		"change: new\n" +
		"summary: First charter for secret and key management\n" +
		"\n--------\n\n" + file
}

func TestParseCharterMailDoorsOfDurin(t *testing.T) {
	m, err := ParseCharterMail([]byte(doorsMail(doorsFile)))
	if err != nil {
		t.Fatal(err)
	}
	if m.PO != "po-doors-of-durin" || m.Area != "doors-of-durin" ||
		m.Charter != "users/eric.lloyd/po-charters/doors-of-durin.md" ||
		m.Change != "new" || m.Summary != "First charter for secret and key management" {
		t.Fatalf("headers: %+v", m)
	}
	if string(m.File) != doorsFile {
		t.Fatalf("file not verbatim:\n%q", m.File)
	}
}

func TestParseCharterMailEditAndLocalPath(t *testing.T) {
	body := strings.Replace(doorsMail("area: x\n"), "change: new", "change: edit", 1)
	body = strings.Replace(body, "users/eric.lloyd/po-charters/doors-of-durin.md", "/home/e/.agent-teams/po-charters/doors-of-durin.md", 1)
	m, err := ParseCharterMail([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if m.Change != CharterChangeEdit || m.Charter != "/home/e/.agent-teams/po-charters/doors-of-durin.md" || string(m.File) != "area: x\n" {
		t.Fatalf("%+v", m)
	}
}

func TestParseCharterMailFaults(t *testing.T) {
	good := doorsMail("area: x\n")
	cases := []struct {
		name string
		body string
		want error
	}{
		{"first line", strings.Replace(good, "kind: po-charter", "kind: po-proposal", 1), ErrCharterMailFirstLine},
		{"missing key", strings.Replace(good, "area: doors-of-durin\n", "", 1), ErrCharterMailMissingKey},
		{"duplicate key", strings.Replace(good, "change: new\n", "change: new\nchange: new\n", 1), ErrCharterMailDupKey},
		{"bad change", strings.Replace(good, "change: new", "change: replace", 1), ErrCharterMailBadChange},
		{"no divider", strings.Replace(good, "--------", "-------", 1), ErrCharterMailNoDivider},
		{"empty file", doorsMail(""), ErrCharterMailEmptyFile},
		{"blank file", doorsMail("\n  \n"), ErrCharterMailEmptyFile},
	}
	swapped := strings.Replace(good, "po: po-doors-of-durin\narea: doors-of-durin\n", "area: doors-of-durin\npo: po-doors-of-durin\n", 1)
	cases = append(cases, struct {
		name string
		body string
		want error
	}{"order", swapped, ErrCharterMailKeyOrder})
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := ParseCharterMail([]byte(c.body)); !errors.Is(err, c.want) {
				t.Fatalf("got %v, want %v", err, c.want)
			}
		})
	}
}
