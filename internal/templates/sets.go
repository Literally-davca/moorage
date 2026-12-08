package templates

import (
	"context"
	"encoding/json"
	"strconv"
)

// A set is a group of templates of one index, deployed in one go: each member becomes its
// own stack on the first member's network.

type Set struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Templates   []string `json:"templates"` // the first one provides the shared network
}

// SetEntry is a set with the source it comes from.
type SetEntry struct {
	Source      string `json:"source"`
	SourceLabel string `json:"sourceLabel"`
	Set
}

const (
	maxSets       = 50
	maxSetMembers = 20
)

// cleanSets drops sets that can't be deployed: bad ids, unknown or repeated members.
func cleanSets(in []Set, templates map[string]bool) []Set {
	var out []Set
	seen := map[string]bool{}
next:
	for _, s := range in {
		if len(out) == maxSets || !IDPattern.MatchString(s.ID) || seen[s.ID] || len(s.Templates) < 2 || len(s.Templates) > maxSetMembers {
			continue
		}
		members := map[string]bool{}
		for _, m := range s.Templates {
			if !templates[m] || members[m] {
				continue next
			}
			members[m] = true
		}
		seen[s.ID] = true
		s.Name, s.Description = oneLine(s.Name, 80), oneLine(s.Description, 300)
		if s.Name == "" {
			s.Name = s.ID
		}
		out = append(out, s)
	}
	return out
}

func setsKey(source int64) string { return "template_sets_" + strconv.FormatInt(source, 10) }

func (s *Service) saveSets(ctx context.Context, source int64, sets []Set) error {
	v := ""
	if len(sets) > 0 {
		b, err := json.Marshal(sets)
		if err != nil {
			return err
		}
		v = string(b)
	}
	return s.st.SetSetting(ctx, setsKey(source), v)
}

func (s *Service) sets(ctx context.Context, source int64) []Set {
	var out []Set
	if v, err := s.st.GetSetting(ctx, setsKey(source)); err == nil && v != "" {
		_ = json.Unmarshal([]byte(v), &out)
	}
	return out
}
