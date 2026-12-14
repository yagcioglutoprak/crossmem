package memory

import (
	"sort"
	"strings"
	"unicode"
)

// SimilarThreshold is the word overlap from which two memories are reported
// as possible duplicates. It was set by hand on real memory folders: the
// closest pair of different memories scored 0.42, and a reworded copy written
// by an agent scored 0.50. A wrong refusal is cheap, the agent passes
// distinct=true, so the value sits just above the first number.
const SimilarThreshold = 0.45

type Match struct {
	Name        string
	Description string
	Score       float64
}

type Pair struct {
	A, B  string
	Score float64
}

var stopwords = func() map[string]bool {
	set := map[string]bool{}
	for _, w := range strings.Fields(`the and for that this with from are was were not but has have had his her its
		you your use uses used when then than into also can will should must does did any all one two per via
		out now new only before after they them their there here what which who how why where about over under
		been being more most some such each other same just very may might could would`) {
		set[w] = true
	}
	return set
}()

func wordSet(text string) map[string]bool {
	set := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if len([]rune(w)) >= 3 && !stopwords[w] {
			set[w] = true
		}
	}
	return set
}

func jaccard(a, b map[string]bool) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	shared := 0
	for w := range a {
		if b[w] {
			shared++
		}
	}
	return float64(shared) / float64(len(a)+len(b)-shared)
}

type fingerprint struct {
	desc, all map[string]bool
}

func fingerprintOf(description, body string) fingerprint {
	return fingerprint{desc: wordSet(description), all: wordSet(description + "\n" + body)}
}

// similarity compares the whole text, and the descriptions on their own when
// both are long enough to mean something: two memories about the same fact
// often share a description while their bodies are worded differently.
func (f fingerprint) similarity(g fingerprint) float64 {
	score := jaccard(f.all, g.all)
	if len(f.desc) >= 5 && len(g.desc) >= 5 {
		if d := jaccard(f.desc, g.desc); d > score {
			score = d
		}
	}
	return score
}

func similarTo(all []*Memory, description, body, skip string) []Match {
	target := fingerprintOf(description, body)
	var out []Match
	for _, m := range all {
		if m.Name == skip {
			continue
		}
		if score := target.similarity(fingerprintOf(m.Description, m.Body)); score >= SimilarThreshold {
			out = append(out, Match{Name: m.Name, Description: m.Description, Score: score})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	return out
}

func duplicatePairs(all []*Memory) []Pair {
	prints := make([]fingerprint, len(all))
	for i, m := range all {
		prints[i] = fingerprintOf(m.Description, m.Body)
	}
	var out []Pair
	for i := range all {
		for j := i + 1; j < len(all); j++ {
			if score := prints[i].similarity(prints[j]); score >= SimilarThreshold {
				out = append(out, Pair{A: all[i].Name, B: all[j].Name, Score: score})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	return out
}
