package slides

import (
	"encoding/json"
	"fmt"

	"github.com/ether/etherpad-go/lib/apool"
)

// deckJSON is a deck as stored: the deck plus its attribute pool.
type deckJSON struct {
	Title  string   `json:"title,omitempty"`
	Width  int      `json:"width"`
	Height int      `json:"height"`
	Theme  Theme    `json:"theme"`
	Slides []*Slide `json:"slides"`
	Pool   poolJSON `json:"pool"`
}

type poolJSON struct {
	NumToAttrib map[int][]string `json:"numToAttrib"`
	NextNum     int              `json:"nextNum"`
}

// MarshalJSON stores the deck with its pool.
func (d *Deck) MarshalJSON() ([]byte, error) {
	raw := make(map[int][]string, len(d.Pool.NumToAttrib))
	for n, a := range d.Pool.NumToAttrib {
		raw[n] = a.ToJsonAble()
	}
	slides := d.Slides
	if slides == nil {
		slides = []*Slide{}
	}
	return json.Marshal(deckJSON{Title: d.Title, Width: d.Width, Height: d.Height, Theme: d.Theme,
		Slides: slides, Pool: poolJSON{NumToAttrib: raw, NextNum: d.Pool.NextNum}})
}

// UnmarshalJSON loads a stored deck.
func (d *Deck) UnmarshalJSON(b []byte) error {
	var j deckJSON
	if err := json.Unmarshal(b, &j); err != nil {
		return err
	}
	for n, a := range j.Pool.NumToAttrib {
		if len(a) != 2 {
			return fmt.Errorf("pool attribute %d: want [key, value]", n)
		}
	}
	pool := apool.NewAPool()
	pool.FromJsonable(apool.APool{NumToAttribRaw: j.Pool.NumToAttrib, NextNum: j.Pool.NextNum})
	if err := pool.Check(); err != nil {
		return fmt.Errorf("pool: %w", err)
	}
	if j.Slides == nil {
		j.Slides = []*Slide{}
	}
	for i, s := range j.Slides {
		if s == nil {
			return fmt.Errorf("slide %d is null", i)
		}
		if s.Elements == nil {
			s.Elements = []*Element{}
		}
		for k, e := range s.Elements {
			if e == nil {
				return fmt.Errorf("slide %s: element %d is null", s.Id, k)
			}
		}
	}
	*d = Deck{Title: j.Title, Width: j.Width, Height: j.Height, Theme: j.Theme, Slides: j.Slides, Pool: pool}
	return nil
}

// Clone is a deep copy of the deck (pool included).
func (d *Deck) Clone() *Deck {
	c := *d
	c.Pool = d.Pool.Clone()
	c.Slides = make([]*Slide, len(d.Slides))
	for i, s := range d.Slides {
		c.Slides[i] = s.Clone()
	}
	return &c
}
