package initiative_test

import (
	"testing"

	"github.com/mgt-insurance/agent-teams/internal/bd"
	"github.com/mgt-insurance/agent-teams/internal/initiative"
)

func TestPO(t *testing.T) {
	cases := []struct {
		name        string
		desc        string
		area, chart string
		ok          bool
	}{
		{"both lines", "po-area: billing\ncharter: /c/billing.md\n", "billing", "/c/billing.md", true},
		{"after prose", "intro\n\nmore\npo-area: billing\ncharter: /c/b.md\n", "billing", "/c/b.md", true},
		{"missing charter", "po-area: billing\n", "", "", false},
		{"missing area", "charter: /c/b.md\n", "", "", false},
		{"bad area", "po-area: Not_Kebab\ncharter: /c/b.md\n", "", "", false},
		{"reserved area", "po-area: hot\ncharter: /c/b.md\n", "", "", false},
		{"indented line ignored", "  po-area: billing\ncharter: /c/b.md\n", "", "", false},
		{"first wins", "po-area: billing\ncharter: /a.md\npo-area: other\ncharter: /b.md\n", "billing", "/a.md", true},
		{"no space after colon", "po-area:billing\ncharter: /c/b.md\n", "", "", false},
		{"empty", "", "", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			area, charter, ok := initiative.PO(bd.Issue{Description: c.desc})
			if area != c.area || charter != c.chart || ok != c.ok {
				t.Fatalf("PO() = (%q, %q, %v), want (%q, %q, %v)", area, charter, ok, c.area, c.chart, c.ok)
			}
		})
	}
}
