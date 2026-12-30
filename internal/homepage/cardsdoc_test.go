package homepage

import (
	"os"
	"strings"
	"testing"
)

// docs/plus/CARDS.md says of every card what it was tested with.
func TestCardsDoc(t *testing.T) {
	b, err := os.ReadFile("../../docs/plus/CARDS.md")
	if err != nil {
		t.Fatal(err)
	}
	all, err := loadCards()
	if err != nil {
		t.Fatal(err)
	}
	real := 0
	for _, a := range all {
		want := "| " + a.Name + " | from documentation and a recorded answer only |"
		if a.Tested != "" {
			real++
			want = "| " + a.Name + " | tested against the real app: `" + a.Tested + "` |"
		}
		if !strings.Contains(string(b), want) {
			t.Errorf("CARDS.md has no line %q", want)
		}
	}
	if real < 20 {
		t.Errorf("%d cards were tested against the real app", real)
	}
}
