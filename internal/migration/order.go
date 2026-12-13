package migration

import (
	"fmt"
	"sort"
)

// A slot is a place in the order of the migrations. Its first migration
// replaces none; each next one replaces the one before it. Only the last one
// runs.
type slot []migration

// order groups the migrations into slots and sorts the slots by the position
// of the name of their first migration. A migration that replaces another
// takes the place of the one it replaces.
func order(list []migration) ([]slot, error) {
	positions := make(map[string]position, len(list))
	for _, m := range list {
		p, err := parsePosition(m.name)
		if err != nil {
			return nil, err
		}
		positions[m.name] = p
	}

	// Within a version, the number of every migration is unique, including
	// the migrations that replace another.
	seen := make(map[position]string, len(list))
	for _, m := range list {
		p := positions[m.name]
		if other, ok := seen[p]; ok {
			return nil, fmt.Errorf("migrations %s and %s have the same version and number", other, m.name)
		}
		seen[p] = m.name
	}

	byName := make(map[string]migration, len(list))
	for _, m := range list {
		if _, ok := byName[m.name]; ok {
			return nil, fmt.Errorf("migration %s is registered twice", m.name)
		}
		byName[m.name] = m
	}

	for _, m := range list {
		if m.replaces == m.name {
			return nil, fmt.Errorf("migration %s replaces itself", m.name)
		}
	}

	for _, m := range list {
		if m.replaces == "" {
			continue
		}
		if _, ok := byName[m.replaces]; !ok {
			return nil, fmt.Errorf("migration %s replaces %s, which is not a migration", m.name, m.replaces)
		}
	}

	// replacer holds, for each replaced migration, the migration that
	// replaces it.
	replacer := make(map[string]migration, len(list))
	for _, m := range list {
		if m.replaces == "" {
			continue
		}
		if other, ok := replacer[m.replaces]; ok {
			return nil, fmt.Errorf("migration %s is replaced by both %s and %s", m.replaces, other.name, m.name)
		}
		replacer[m.replaces] = m
	}

	// Each migration replaces at most one migration and is replaced by at most
	// one migration, so the replacements form chains that end at a migration
	// that replaces none.
	slots := make([]slot, 0, len(list))
	inSlot := make(map[string]bool, len(list))
	for _, m := range list {
		if m.replaces != "" {
			continue
		}
		s := slot{}
		for current := m; ; {
			s = append(s, current)
			inSlot[current.name] = true
			next, ok := replacer[current.name]
			if !ok || inSlot[next.name] {
				break
			}
			current = next
		}
		slots = append(slots, s)
	}

	// The migrations that are in no slot replace each other in a cycle.
	missing := ""
	for _, m := range list {
		if !inSlot[m.name] && (missing == "" || m.name < missing) {
			missing = m.name
		}
	}
	if missing != "" {
		return nil, fmt.Errorf("the replacements of migration %s form a cycle", missing)
	}

	sort.SliceStable(slots, func(i, j int) bool {
		return positions[slots[i][0].name].less(positions[slots[j][0].name])
	})

	return slots, nil
}
