// Package report turns hub records into tool output. It is pure: callers
// pass the records and the current time in.
package report

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/agrmohit/beszelscope/internal/hub"
)

// Resolve finds the system ref names: an exact ID, else a case-insensitive
// exact name, else a unique case-insensitive name prefix.
func Resolve(systems []hub.System, ref string) (hub.System, error) {
	if ref == "" {
		return hub.System{}, fmt.Errorf("empty system name; known: %s", names(systems))
	}
	for _, s := range systems {
		if s.ID == ref {
			return s, nil
		}
	}
	matches := func(ok func(name string) bool) []hub.System {
		var out []hub.System
		for _, s := range systems {
			if ok(strings.ToLower(s.Name)) {
				out = append(out, s)
			}
		}
		return out
	}
	lower := strings.ToLower(ref)
	for _, found := range [][]hub.System{
		matches(func(n string) bool { return n == lower }),
		matches(func(n string) bool { return strings.HasPrefix(n, lower) }),
	} {
		switch len(found) {
		case 0:
			continue
		case 1:
			return found[0], nil
		default:
			return hub.System{}, &AmbiguousError{Ref: ref, Matches: found}
		}
	}
	return hub.System{}, fmt.Errorf("no system %q; known: %s", ref, names(systems))
}

// ByTags keeps the systems carrying any of tags, ignoring case, in their
// given order. Every tag must be on some system, so a typo is an error
// listing the known tags, not an empty answer.
func ByTags(systems []hub.System, tags []string) ([]hub.System, error) {
	if len(tags) == 0 {
		return systems, nil
	}
	known := knownTags(systems)
	want := map[string]bool{}
	for _, t := range tags {
		if t == "" {
			return nil, errors.New("empty tag")
		}
		if _, ok := known[strings.ToLower(t)]; !ok {
			return nil, unknownTag(t, known)
		}
		want[strings.ToLower(t)] = true
	}
	var out []hub.System
	for _, s := range systems {
		if slices.ContainsFunc(s.Tags, func(t string) bool { return want[strings.ToLower(t)] }) {
			out = append(out, s)
		}
	}
	return out, nil
}

// knownTags maps each tag in lower case to the first spelling seen.
func knownTags(systems []hub.System) map[string]string {
	known := map[string]string{}
	for _, s := range systems {
		for _, t := range s.Tags {
			if _, ok := known[strings.ToLower(t)]; !ok {
				known[strings.ToLower(t)] = t
			}
		}
	}
	return known
}

func unknownTag(tag string, known map[string]string) error {
	if len(known) == 0 {
		return fmt.Errorf("no system has tag %q; no system has tags", tag)
	}
	list := slices.SortedFunc(maps.Values(known), func(a, b string) int {
		return strings.Compare(strings.ToLower(a), strings.ToLower(b))
	})
	return fmt.Errorf("no system has tag %q; known tags: %s", tag, strings.Join(list, ", "))
}

// AmbiguousError means a name matched more than one system.
type AmbiguousError struct {
	Ref     string
	Matches []hub.System
}

func (e *AmbiguousError) Error() string {
	return fmt.Sprintf("%q matches several systems: %s; use one of these IDs", e.Ref, sortedJoin(e.Matches, Label))
}

// Label names a system with its ID. A pick list answer is matched back by it.
func Label(s hub.System) string { return s.Name + " (" + s.ID + ")" }

func names(systems []hub.System) string {
	return sortedJoin(systems, func(s hub.System) string { return s.Name })
}

func sortedJoin(systems []hub.System, name func(hub.System) string) string {
	n := make([]string, len(systems))
	for i, s := range systems {
		n[i] = name(s)
	}
	slices.Sort(n)
	return strings.Join(n, ", ")
}
