package tui

import (
	"testing"

	"github.com/mattn/go-runewidth"
)

func TestTruncateTextCountsColumns(t *testing.T) {
	cases := []struct {
		in   string
		max  int
		want string
	}{
		{"Dune", 10, "Dune"},
		{"The Count of Monte Cristo", 10, "The Count…"},
		{"基督山伯爵", 10, "基督山伯爵"},
		{"三体：地球往事", 10, "三体：地…"},
	}
	for _, c := range cases {
		got := truncateText(c.in, c.max)
		if got != c.want {
			t.Errorf("truncateText(%q, %d) = %q, want %q", c.in, c.max, got, c.want)
		}
		if w := runewidth.StringWidth(got); w > c.max {
			t.Errorf("truncateText(%q, %d) is %d columns wide", c.in, c.max, w)
		}
	}
}
