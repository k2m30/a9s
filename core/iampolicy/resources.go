// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package iampolicy

import (
	"slices"
	"strconv"
	"strings"
)

// tri is an answer the documents may leave open: a resource pattern with a
// policy variable stands for a set the document alone does not name.
type tri int

const (
	no tri = iota
	yes
	unknown
)

func anyOf(answers ...tri) tri {
	out := no
	for _, a := range answers {
		if a == yes {
			return yes
		}
		if a == unknown {
			out = unknown
		}
	}
	return out
}

func minTri(a, b tri) tri {
	switch {
	case a == no || b == no:
		return no
	case a == unknown || b == unknown:
		return unknown
	}
	return yes
}

// constraint is one condition on a resource ARN: it matches one of patterns,
// or, with none set, matches none of them. A matching constraint with no
// pattern is met by no resource.
type constraint struct {
	patterns []string
	none     bool
}

func matching(patterns ...string) constraint { return constraint{patterns: patterns} }

// grantScope is the resources an Allow statement grants: its Resource
// patterns, or every resource but its NotResource ones. ok is false for a
// NotResource that excepts every resource.
func (st Statement) grantScope() ([]constraint, bool) {
	switch {
	case len(st.NotResource) > 0:
		if hasLiteralStar(st.NotResource) {
			return nil, false
		}
		return []constraint{matching("*"), {patterns: st.NotResource, none: true}}, true
	case len(st.Resource) == 0:
		return []constraint{matching("*")}, true
	}
	return []constraint{matching(st.Resource...)}, true
}

func hasLiteralStar(patterns []string) bool {
	for _, p := range patterns {
		if strings.TrimSpace(p) == "*" {
			return true
		}
	}
	return false
}

// spared is what a Deny statement leaves of the resources: those its
// Resource patterns do not match, or those its NotResource patterns do. A
// Deny with neither element leaves nothing.
func (st Statement) spared() constraint {
	switch {
	case len(st.NotResource) > 0:
		return matching(st.NotResource...)
	case len(st.Resource) == 0:
		return constraint{}
	}
	return constraint{patterns: st.Resource, none: true}
}

// resourceExists says whether some resource ARN meets every constraint. A
// policy variable (${…}) is resolved per request, so a pattern holding one
// stands for a set the document does not name: the answer is yes when it
// holds whatever the variables resolve to, no when it holds for no value,
// and unknown otherwise, or when the search outgrows its bound.
func resourceExists(cs ...constraint) tri {
	over, overOK := search(approximate(cs, true))
	if overOK && !over {
		return no
	}
	under, underOK := search(approximate(cs, false))
	if underOK && under && overOK {
		return yes
	}
	return unknown
}

// approximate reads every policy variable as "*" where that widens the set
// of resources meeting cs (wide) or narrows it (!wide). A variable in a
// pattern a resource must match narrows by dropping the pattern, unless no
// other pattern of cs can tell one of its values from another: then every
// value answers as "*" does.
func approximate(cs []constraint, wide bool) []constraint {
	out := make([]constraint, len(cs))
	for i, c := range cs {
		out[i] = constraint{none: c.none}
		for _, p := range c.patterns {
			if !strings.Contains(p, "${") {
				out[i].patterns = append(out[i].patterns, p)
				continue
			}
			w := widen(p)
			keep := wide != c.none
			if !wide && !c.none {
				keep = valueIndependent(w, cs, i)
			}
			if keep {
				out[i].patterns = append(out[i].patterns, w)
			}
		}
	}
	return out
}

// valueIndependent reports that every pattern of cs outside constraint skip
// either contains all of w or none of it.
func valueIndependent(w string, cs []constraint, skip int) bool {
	for i, c := range cs {
		if i == skip {
			continue
		}
		for _, q := range c.patterns {
			q = widen(q)
			inside, ok1 := search([]constraint{matching(w), {patterns: []string{q}, none: true}})
			apart, ok2 := search([]constraint{matching(w), matching(q)})
			if !ok1 || !ok2 || inside && apart {
				return false
			}
		}
	}
	return true
}

func widen(p string) string {
	var b strings.Builder
	for {
		i := strings.Index(p, "${")
		if i < 0 {
			b.WriteString(p)
			return b.String()
		}
		j := strings.Index(p[i:], "}")
		if j < 0 {
			b.WriteString(p)
			return b.String()
		}
		b.WriteString(p[:i])
		b.WriteString("*")
		p = p[i+j+1:]
	}
}

// searchBound caps the states one search visits; a search past it answers
// nothing.
const searchBound = 20000

// search looks for a string every constraint accepts, walking the product of
// the patterns' automata one letter at a time. A pattern is IAM's glob ('*'
// any run, '?' one letter, the rest literal, case kept), so the letters that
// matter are those the patterns name plus one they do not. ok is false when
// the walk passed searchBound.
func search(cs []constraint) (found, ok bool) {
	var pats []string
	var owner []int
	for i, c := range cs {
		if !c.none && len(c.patterns) == 0 {
			return false, true
		}
		for _, p := range c.patterns {
			pats = append(pats, strings.TrimSpace(p))
			owner = append(owner, i)
		}
	}
	alphabet := letters(pats)
	start := make([][]int, len(pats))
	for i, p := range pats {
		start[i] = closeOver(p, []int{0})
	}
	seen := map[string]bool{stateKey(start): true}
	queue := [][][]int{start}
	for len(queue) > 0 {
		st := queue[0]
		queue = queue[1:]
		if accepted(cs, pats, owner, st) {
			return true, true
		}
		for _, c := range alphabet {
			next := make([][]int, len(pats))
			for i, p := range pats {
				next[i] = step(p, st[i], c)
			}
			if dead(cs, owner, next) {
				continue
			}
			k := stateKey(next)
			if seen[k] {
				continue
			}
			if len(seen) >= searchBound {
				return false, false
			}
			seen[k] = true
			queue = append(queue, next)
		}
	}
	return false, true
}

func letters(pats []string) []byte {
	var used [256]bool
	var out []byte
	for _, p := range pats {
		for i := range len(p) {
			if c := p[i]; c != '*' && c != '?' && !used[c] {
				used[c] = true
				out = append(out, c)
			}
		}
	}
	for c := 1; c < 256; c++ {
		if !used[c] && c != '*' && c != '?' {
			return append(out, byte(c))
		}
	}
	return out
}

func closeOver(p string, set []int) []int {
	var out []int
	add := func(j int) {
		for {
			if slices.Contains(out, j) {
				return
			}
			out = append(out, j)
			if j >= len(p) || p[j] != '*' {
				return
			}
			j++
		}
	}
	for _, j := range set {
		add(j)
	}
	slices.Sort(out)
	return out
}

func step(p string, set []int, c byte) []int {
	var next []int
	for _, i := range set {
		switch {
		case i >= len(p):
		case p[i] == '*':
			next = append(next, i)
		case p[i] == '?' || p[i] == c:
			next = append(next, i+1)
		}
	}
	return closeOver(p, next)
}

func stateKey(st [][]int) string {
	var b strings.Builder
	for _, set := range st {
		for _, j := range set {
			b.WriteString(strconv.Itoa(j))
			b.WriteByte(',')
		}
		b.WriteByte(';')
	}
	return b.String()
}

func acceptsAt(p string, set []int) bool { return slices.Contains(set, len(p)) }

func accepted(cs []constraint, pats []string, owner []int, st [][]int) bool {
	hit := make([]bool, len(cs))
	for i, p := range pats {
		if acceptsAt(p, st[i]) {
			hit[owner[i]] = true
		}
	}
	for i, c := range cs {
		if hit[i] == c.none {
			return false
		}
	}
	return true
}

// dead reports a state no letter can lead to acceptance from: every
// pattern of a matching constraint has run out.
func dead(cs []constraint, owner []int, st [][]int) bool {
	alive := make([]bool, len(cs))
	for i, set := range st {
		if len(set) > 0 {
			alive[owner[i]] = true
		}
	}
	for i, c := range cs {
		if !c.none && !alive[i] {
			return true
		}
	}
	return false
}
