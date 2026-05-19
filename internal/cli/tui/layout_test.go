package tui

import "testing"

func TestLayoutAllocatesHeightsWithinBounds(t *testing.T) {
	t.Parallel()
	sections := []Section{
		{Name: "Header", Priority: 0, MinHeight: 1, MaxHeight: 1, Render: renderStub},
		{Name: "A", Priority: 1, MinHeight: 1, MaxHeight: 5, Render: renderStub},
		{Name: "B", Priority: 2, MinHeight: 1, MaxHeight: 5, Render: renderStub},
	}
	allocated := layout(sections, 80, 10)
	total := calculateTotal(allocated, 1)
	if total != 10 {
		t.Fatalf("total allocated height = %d, want 10", total)
	}
	if allocated[0] != 1 {
		t.Fatalf("header = %d, want 1", allocated[0])
	}
}

func TestLayoutCollapsesLowestPriorityFirst(t *testing.T) {
	t.Parallel()
	sections := []Section{
		{Name: "Header", Priority: 0, MinHeight: 1, MaxHeight: 1, Render: renderStub},
		{Name: "A", Priority: 1, MinHeight: 1, MaxHeight: 5, Render: renderStub},
		{Name: "B", Priority: 2, MinHeight: 1, MaxHeight: 5, Render: renderStub},
	}
	// Height 2 can only fit Header (1) because adding any visible section
	// also adds 1 spacing line: 1 + 1 + 1 = 3 > 2
	allocated := layout(sections, 80, 2)
	if allocated[0] != 1 || allocated[1] != 0 || allocated[2] != 0 {
		t.Fatalf("allocated = %v, want [1 0 0]", allocated)
	}

	// Height 3 fits Header + one more section
	allocated = layout(sections, 80, 3)
	if allocated[0] != 1 || allocated[1] != 1 || allocated[2] != 0 {
		t.Fatalf("allocated = %v, want [1 1 0]", allocated)
	}
}

func TestLayoutDistributesSurplusToTablesFirst(t *testing.T) {
	t.Parallel()
	sections := []Section{
		{Name: "Header", Priority: 0, MinHeight: 1, MaxHeight: 1, Render: renderStub},
		{Name: "List", Priority: 3, MinHeight: 1, MaxHeight: 5, Render: renderStub},
		{Name: "Table", Priority: 4, MinHeight: 1, MaxHeight: 10, Render: renderStub},
	}
	allocated := layout(sections, 80, 10)
	// Header=1, spacing=1, List=1, spacing=1, Table=6 => total=10
	// Table should get surplus before List
	if allocated[2] < allocated[1] {
		t.Fatalf("table=%d should get >= list=%d surplus", allocated[2], allocated[1])
	}
}

func renderStub(width, height int) string { return "" }
