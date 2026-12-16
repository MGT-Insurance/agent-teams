package po

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
)

// CharterMail is a parsed "kind: po-charter" mail body (doc.go section 10).
// File is the proposed charter file, verbatim.
type CharterMail struct {
	PO      string
	Area    string
	Charter string
	Change  string
	Summary string
	File    []byte
}

// Change values of a po-charter mail.
const (
	CharterChangeNew  = "new"
	CharterChangeEdit = "edit"
)

// CharterMailKind is the first-line value of a po-charter mail.
const CharterMailKind = "po-charter"

// charterMailDivider is the line (exactly eight dashes) that ends the headers.
const charterMailDivider = "--------"

// charterMailKeys are the header keys, in the one order they must appear.
var charterMailKeys = []string{"kind", "po", "area", "charter", "change", "summary"}

// Distinct errors, one per fault; callers match them with errors.Is.
var (
	ErrCharterMailFirstLine  = errors.New("po-charter mail: first line must be \"kind: po-charter\"")
	ErrCharterMailMissingKey = errors.New("po-charter mail: missing header key")
	ErrCharterMailDupKey     = errors.New("po-charter mail: duplicate header key")
	ErrCharterMailKeyOrder   = errors.New("po-charter mail: header keys out of order")
	ErrCharterMailBadChange  = errors.New("po-charter mail: change must be new or edit")
	ErrCharterMailNoDivider  = errors.New("po-charter mail: no divider line of eight dashes")
	ErrCharterMailEmptyFile  = errors.New("po-charter mail: empty charter file")
)

// ParseCharterMail parses the frozen po-charter mail format (doc.go section
// 10). Headers are "key: value" lines, each key exactly once in the order
// kind, po, area, charter, change, summary; blank lines before the divider are
// ignored. The file is everything after the first line that is exactly eight
// dashes, with the one blank line right after it dropped.
func ParseCharterMail(body []byte) (*CharterMail, error) {
	lines := strings.Split(string(body), "\n")
	if strings.TrimSpace(lines[0]) != "kind: "+CharterMailKind {
		return nil, ErrCharterMailFirstLine
	}
	div := -1
	for i, l := range lines {
		if l == charterMailDivider {
			div = i
			break
		}
	}
	if div < 0 {
		return nil, ErrCharterMailNoDivider
	}

	got := map[string]string{}
	var seen []string
	for _, l := range lines[:div] {
		if strings.TrimSpace(l) == "" {
			continue
		}
		key, val, ok := strings.Cut(l, ":")
		key = strings.TrimSpace(key)
		if !ok || !isCharterMailKey(key) {
			return nil, fmt.Errorf("po-charter mail: unrecognized header line %q", l)
		}
		if _, dup := got[key]; dup {
			return nil, fmt.Errorf("%w: %s", ErrCharterMailDupKey, key)
		}
		got[key] = strings.TrimSpace(val)
		seen = append(seen, key)
	}
	for _, k := range charterMailKeys {
		if _, ok := got[k]; !ok {
			return nil, fmt.Errorf("%w: %s", ErrCharterMailMissingKey, k)
		}
	}
	for i, k := range charterMailKeys {
		if seen[i] != k {
			return nil, fmt.Errorf("%w: %s where %s expected", ErrCharterMailKeyOrder, seen[i], k)
		}
	}
	m := &CharterMail{
		PO: got["po"], Area: got["area"], Charter: got["charter"],
		Change: got["change"], Summary: got["summary"],
	}
	if m.Change != CharterChangeNew && m.Change != CharterChangeEdit {
		return nil, fmt.Errorf("%w: %q", ErrCharterMailBadChange, m.Change)
	}

	rest := lines[div+1:]
	if len(rest) > 0 && rest[0] == "" {
		rest = rest[1:]
	}
	file := []byte(strings.Join(rest, "\n"))
	if len(bytes.TrimSpace(file)) == 0 {
		return nil, ErrCharterMailEmptyFile
	}
	m.File = file
	return m, nil
}

func isCharterMailKey(k string) bool {
	for _, c := range charterMailKeys {
		if c == k {
			return true
		}
	}
	return false
}
