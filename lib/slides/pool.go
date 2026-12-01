package slides

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ether/etherpad-go/lib/apool"
	"github.com/ether/etherpad-go/lib/utils"
)

// Text attributes may only be what the text editor writes; anything else in
// a text would be invisible yet stored and exported.
var textAttribs = []string{
	"author", "bold", "italic", "underline", "strikethrough",
	// line attributes (lists, indentation) of the editor
	"lmkr", "list", "start", "insertorder", "align",
}

// PoolEntries are the attributes an op's texts use, by number: in the
// sender's numbering when it arrives, in the deck's after Intern. Storing
// them with the op lets the log rebuild the deck's pool exactly.
type PoolEntries map[int][]string

// Intern moves the texts of op from the sender's numbering (op.Pool) into the
// deck's pool, adding attributes the deck does not have yet, and sets
// op.Pool to the deck numbers used. It is idempotent for ops already in the
// deck's numbering (stored ops being replayed).
func (d *Deck) Intern(op Op) (Op, error) {
	wire := op.Pool
	used := PoolEntries{}
	remap := func(s string) (string, error) {
		var b strings.Builder
		for i := 0; i < len(s); i++ {
			c := s[i]
			if c == '$' {
				b.WriteString(s[i:])
				break
			}
			if c != '*' {
				b.WriteByte(c)
				continue
			}
			j := i + 1
			for j < len(s) && isBase36(s[j]) {
				j++
			}
			n, err := utils.ParseNum(s[i+1 : j])
			if err != nil {
				return "", fmt.Errorf("attribute %q invalid", s[i+1:j])
			}
			pair, ok := wire[n]
			if !ok || len(pair) != 2 {
				return "", fmt.Errorf("attribute %d not in the op's pool", n)
			}
			if !slices.Contains(textAttribs, pair[0]) {
				return "", fmt.Errorf("text attribute %q not allowed", pair[0])
			}
			if len(pair[1]) > 200 {
				return "", fmt.Errorf("text attribute %q too long", pair[0])
			}
			num := d.Pool.PutAttrib(apool.Attribute{Key: pair[0], Value: pair[1]}, nil)
			used[num] = []string{pair[0], pair[1]}
			b.WriteString("*" + utils.NumToString(num))
			i = j - 1
		}
		return b.String(), nil
	}
	remapText := func(t *apool.AText) error {
		a, err := remap(t.Attribs)
		if err != nil {
			return err
		}
		t.Attribs = a
		return nil
	}

	var err error
	switch op.Type {
	case OpText:
		op.Changeset, err = remap(op.Changeset)
	case OpAddSlide:
		if op.SlideData != nil {
			s := op.SlideData.Clone()
			if err = remapText(&s.Notes); err == nil {
				for _, e := range s.Elements {
					if e.Text != nil {
						if err = remapText(e.Text); err != nil {
							break
						}
					}
				}
			}
			op.SlideData = s
		}
	case OpAddElement:
		if op.ElementData != nil && op.ElementData.Text != nil {
			e := op.ElementData.Clone()
			err = remapText(e.Text)
			op.ElementData = e
		}
	}
	if err != nil {
		return op, err
	}
	op.Pool = nil
	if len(used) > 0 {
		op.Pool = used
	}
	return op, nil
}

// ensurePool puts op's pool entries into the deck's pool at their numbers
// (replaying a log rebuilds the pool this way).
func (d *Deck) ensurePool(entries PoolEntries) error {
	for n, pair := range entries {
		if len(pair) != 2 || n < 0 {
			return fmt.Errorf("pool entry %d invalid", n)
		}
		a := apool.Attribute{Key: pair[0], Value: pair[1]}
		if have, ok := d.Pool.NumToAttrib[n]; ok {
			if have != a {
				return fmt.Errorf("pool entry %d is %v, op says %v", n, have, a)
			}
			continue
		}
		if num, ok := d.Pool.AttribToNum[a]; ok && num != n {
			return fmt.Errorf("attribute %v is %d, op says %d", a, num, n)
		}
		d.Pool.NumToAttrib[n] = a
		d.Pool.AttribToNum[a] = n
		d.Pool.NextNum = max(d.Pool.NextNum, n+1)
	}
	return nil
}
