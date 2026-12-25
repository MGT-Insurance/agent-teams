package ownermsg

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Question is one open gate of an initiative.
type Question struct {
	// Label is the gate label, "gate:<kind>" or "gate:<kind>:<pr>".
	Label string `json:"label"`
	Kind  string `json:"kind"`
	PR    string `json:"pr,omitempty"`
	Ask   string `json:"ask,omitempty"`
	// Raised is zero when no time was recorded for the label.
	Raised time.Time `json:"raised"`
	// Taken is the label another version of the message being read already
	// answered, which leaves this question out of its reach. MarkTaken sets it.
	Taken string `json:"-"`
}

// MarkTaken sets Taken on the questions r cannot answer because some version of
// its message already answered one: clear-gate then takes it for that question
// only. A read that fails marks nothing; clear-gate still refuses.
func MarkTaken(home string, r Record, open []Question) []Question {
	versions, _ := Versions(home, r.Chat, r.MessageID)
	for _, v := range versions {
		answer, err := LoadAnswer(home, v.ID)
		if err != nil || answer == nil {
			continue
		}
		for i, q := range open {
			if q.Label != answer.Label || !q.Raised.Equal(answer.Raised) {
				open[i].Taken = answer.Label
			}
		}
	}
	return open
}

// askMax is the most characters of a question that are kept.
const askMax = 200

func gatesPath(home, id string) (string, error) {
	if !initiativeIDRE.MatchString(id) {
		return "", fmt.Errorf("ownermsg: %q is not an initiative id", id)
	}
	return filepath.Join(home, "gates", id+".json"), nil
}

// RecordGate keeps when q was raised and what it asks, by its label. A file
// that cannot be parsed is started over: its gates then have no time, which
// only means they must be raised again.
func RecordGate(home, id string, q Question) error {
	path, err := gatesPath(home, id)
	if err != nil {
		return err
	}
	gates := map[string]Question{}
	if err := readJSON(path, &gates); err != nil && !errors.Is(err, fs.ErrNotExist) {
		gates = map[string]Question{}
	}
	if ask := []rune(q.Ask); len(ask) > askMax {
		q.Ask = string(ask[:askMax])
	}
	gates[q.Label] = q
	return replaceJSON(path, gates)
}

// Open is the gate:* labels among labels, in label order, each with what was
// recorded when it was raised. The result is never nil: Text reads nil as
// "the labels could not be read".
func Open(home, id string, labels []string) []Question {
	gates := map[string]Question{}
	if path, err := gatesPath(home, id); err == nil {
		if readJSON(path, &gates) != nil {
			gates = map[string]Question{}
		}
	}
	out := []Question{}
	for _, label := range labels {
		rest, ok := strings.CutPrefix(label, "gate:")
		if !ok {
			continue
		}
		q := gates[label]
		q.Label = label
		q.Kind, q.PR, _ = strings.Cut(rest, ":")
		out = append(out, q)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Label < out[j].Label })
	return out
}
