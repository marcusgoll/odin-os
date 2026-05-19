package tui

type Section struct {
	Name      string
	Priority  int
	MinHeight int
	MaxHeight int
	Render    func(width, height int) string
}

func layout(sections []Section, width, height int) []int {
	const spacing = 1
	allocated := make([]int, len(sections))

	for i, s := range sections {
		allocated[i] = s.MinHeight
	}

	total := calculateTotal(allocated, spacing)

	if total > height {
		for total > height {
			target := -1
			maxPriority := -1
			for i, s := range sections {
				if allocated[i] > 0 && s.Priority > maxPriority {
					maxPriority = s.Priority
					target = i
				}
			}
			if target == -1 {
				break
			}
			allocated[target] = 0
			total = calculateTotal(allocated, spacing)
		}
	}

	surplus := height - total
	if surplus > 0 {
		tablePriorities := map[int]bool{4: true, 5: true, 6: true}
		for _, isTable := range []bool{true, false} {
			if surplus <= 0 {
				break
			}
			for i, s := range sections {
				if allocated[i] == 0 {
					continue
				}
				wantTable := tablePriorities[s.Priority]
				if wantTable != isTable {
					continue
				}
				room := s.MaxHeight - allocated[i]
				give := min(room, surplus)
				allocated[i] += give
				surplus -= give
			}
		}
	}

	return allocated
}

func calculateTotal(allocated []int, spacing int) int {
	total := 0
	visible := 0
	for _, h := range allocated {
		if h > 0 {
			total += h
			visible++
		}
	}
	if visible > 0 {
		total += (visible - 1) * spacing
	}
	return total
}
