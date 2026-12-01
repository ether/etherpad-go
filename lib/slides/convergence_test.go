package slides

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/ether/etherpad-go/lib/changeset"
	"github.com/stretchr/testify/require"
)

type lcg struct{ state uint64 }

func (r *lcg) intn(n int) int {
	r.state = r.state*6364136223846793005 + 1442695040888963407
	if n <= 0 {
		return 0
	}
	return int((r.state >> 16) % uint64(n))
}

// replay builds a deck from scratch by applying a log; it must give the
// server's deck exactly.
func replay(t *testing.T, log []Op) *Deck {
	t.Helper()
	d := NewDeck()
	for i, op := range log {
		require.NoError(t, d.Apply(op), "op %d", i)
	}
	return d
}

func deckJSONOf(t *testing.T, d *Deck) string {
	b, err := json.Marshal(d)
	require.NoError(t, err)
	return string(b)
}

// TestConvergence lets several clients edit on stale copies: each composes
// its op against the deck at the revision it last saw, the server rebases.
// Every token typed into a box that still exists must survive, and replaying
// the log must give the server's deck.
func TestConvergence(t *testing.T) {
	for trial := 0; trial < 300; trial++ {
		r := &lcg{state: uint64(trial)*2654435761 + 7}
		doc := NewDocument(NewDeck())
		const clients = 3
		seen := make([]int, clients)
		// typed[box] = tokens inserted into that box by ops that were not dropped
		typed := map[string][]string{}
		boxes := []string{"s1-title", "s1-subtitle", ""}
		nextEl := 0

		for step := 0; step < 40; step++ {
			c := r.intn(clients)
			// The client's view: the deck at the revision it saw.
			view := replay(t, doc.Log()[:seen[c]])
			s := view.Slides[0]
			var op Op
			switch k := r.intn(10); {
			case k < 6: // type a token into a box (or the notes)
				box := boxes[r.intn(len(boxes))]
				txt := view.textOf("s1", box)
				if txt == nil {
					continue
				}
				// One unique character: later inserts can not split it.
				token := string(rune(0x4E00 + step))
				pos := r.intn(len([]rune(txt.Text))) // before the final newline
				cs, err := changeset.MakeSplice(txt.Text, pos, 0, token, nil, &doc.Deck().Pool)
				require.NoError(t, err)
				op = Op{Type: OpText, Slide: "s1", Element: box, Changeset: cs}
			case k < 8: // add or delete a box
				if r.intn(2) == 0 || len(s.Elements) < 3 {
					nextEl++
					id := fmt.Sprintf("e%d-%d", c, nextEl)
					op = Op{Type: OpAddElement, Slide: "s1", Element: id, Index: r.intn(5), ElementData: textBox(id)}
					boxes = append(boxes, id)
				} else {
					e := s.Elements[r.intn(len(s.Elements))]
					op = Op{Type: OpDeleteElement, Slide: "s1", Element: e.Id}
				}
			case k < 9:
				if len(s.Elements) == 0 {
					continue
				}
				e := s.Elements[r.intn(len(s.Elements))]
				op = Op{Type: OpSetElement, Slide: "s1", Element: e.Id, Props: &ElementPatch{X: ptr(float64(r.intn(1000)))}}
			default:
				if len(s.Elements) == 0 {
					continue
				}
				e := s.Elements[r.intn(len(s.Elements))]
				op = Op{Type: OpMoveElement, Slide: "s1", Element: e.Id, Index: r.intn(len(s.Elements))}
			}
			op.BaseRev = seen[c]
			_, err := doc.Submit(op)
			require.NoError(t, err, "trial %d step %d", trial, step)
			logged := doc.Log()[doc.Head()-1]
			if op.Type == OpText && !logged.Noop {
				tok := op.Changeset[strings.IndexByte(op.Changeset, '$')+1:]
				typed[op.Element] = append(typed[op.Element], tok)
			}
			if op.Type == OpDeleteElement && !logged.Noop {
				delete(typed, op.Element)
			}
			// Sometimes a client catches up.
			if r.intn(3) == 0 {
				seen[c] = doc.Head()
			}
		}

		got := deckJSONOf(t, doc.Deck())
		require.Equal(t, got, deckJSONOf(t, replay(t, doc.Log())), "trial %d: replay differs", trial)
		for box, tokens := range typed {
			txt := doc.Deck().textOf("s1", box)
			require.NotNil(t, txt, "trial %d: box %q gone but had text", trial, box)
			for _, tok := range tokens {
				require.Contains(t, txt.Text, tok, "trial %d box %q", trial, box)
			}
		}
	}
}
