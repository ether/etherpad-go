import { describe, expect, it } from 'vitest';
import { Deck, newSlide } from './model';
import { clock, shownSlides } from './present';

describe('presenting', () => {
  it('leaves hidden slides out, except the one it starts from', () => {
    const d = new Deck();
    d.slides = ['a', 'b', 'c'].map((id) => newSlide(id, 'blank', 1920, 1080));
    d.slides[1].hidden = true;
    expect(shownSlides(d, 'a').map((s) => s.id)).toEqual(['a', 'c']);
    expect(shownSlides(d, 'b').map((s) => s.id)).toEqual(['a', 'b', 'c']);
  });

  it('shows the time that has passed', () => {
    expect([0, 65_000, 3_725_000].map(clock)).toEqual(['00:00', '01:05', '1:02:05']);
  });
});
