package slides

import (
	"encoding/json"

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
	pool := apool.NewAPool()
	pool.FromJsonable(apool.APool{NumToAttribRaw: j.Pool.NumToAttrib, NextNum: j.Pool.NextNum})
	*d = Deck{Title: j.Title, Width: j.Width, Height: j.Height, Theme: j.Theme, Slides: j.Slides, Pool: pool}
	if d.Slides == nil {
		d.Slides = []*Slide{}
	}
	for _, s := range d.Slides {
		if s.Elements == nil {
			s.Elements = []*Element{}
		}
	}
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
