package memory

import (
	"sort"
	"strings"
)

type Hit struct {
	Store   *Store
	Memory  *Memory
	Score   int
	Snippet string
}

// Search ranks memories by how often the query words appear, with a match in
// the name or description counting more than one in the body.
func (s *Store) Search(query string, limit int) ([]Hit, error) {
	terms := strings.Fields(strings.ToLower(query))
	if len(terms) == 0 {
		return nil, nil
	}
	all, err := s.List()
	if err != nil {
		return nil, err
	}
	var hits []Hit
	for _, m := range all {
		name := strings.ToLower(m.Name + " " + m.FrontName)
		desc := strings.ToLower(m.Description)
		body := strings.ToLower(m.Body)
		score, matched := 0, 0
		for _, term := range terms {
			termScore := 0
			if strings.Contains(name, term) {
				termScore += 5
			}
			if strings.Contains(desc, term) {
				termScore += 3
			}
			termScore += min(strings.Count(body, term), 5)
			if termScore > 0 {
				matched++
			}
			score += termScore
		}
		if matched == 0 {
			continue
		}
		// A memory that has every query word beats one that repeats a single word.
		score += 10 * (matched - 1)
		hits = append(hits, Hit{Store: s, Memory: m, Score: score, Snippet: snippet(m.Body, terms)})
	}
	SortHits(hits)
	if limit > 0 && len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

func SortHits(hits []Hit) {
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].Memory.Name < hits[j].Memory.Name
	})
}

func snippet(body string, terms []string) string {
	for _, line := range strings.Split(body, "\n") {
		lower := strings.ToLower(line)
		for _, term := range terms {
			if strings.Contains(lower, term) {
				return clip(strings.TrimSpace(line), 200)
			}
		}
	}
	return ""
}

func clip(text string, n int) string {
	if r := []rune(text); len(r) > n {
		return strings.TrimSpace(string(r[:n-3])) + "..."
	}
	return text
}
