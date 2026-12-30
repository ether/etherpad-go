import { describe, expect, it } from 'vitest';
import { bounds, snapEdges, snapMove } from './guides';

const slide = { x: 0, y: 0, w: 1920, h: 1080 };

describe('guides', () => {
  it('stops at the middle of the slide and at other elements', () => {
    const box = { x: 100, y: 100, w: 200, h: 100 };
    const s = snapMove(box, 757, 30, [slide, { x: 500, y: 226, w: 50, h: 300 }], 6);
    expect([s.dx, s.x]).toEqual([3, [960]]);
    expect([s.dy, s.y]).toEqual([-4, [226]]);
    expect(snapMove(box, 700, 30, [slide], 6)).toEqual({ dx: 0, dy: 0, x: [], y: [] });
  });

  it('moves only the sides a handle moves', () => {
    const box = { x: 100, y: 100, w: 200, h: 100 };
    const others = [{ x: 400, y: 98, w: 100, h: 104 }];
    expect(snapEdges(box, 'e', 97, 0, others, 6)).toEqual({ dx: 3, dy: 0, x: [400], y: [] });
    expect(snapEdges(box, 'se', 0, 0, others, 6)).toEqual({ dx: 0, dy: 2, x: [], y: [202] });
  });

  it('sees turned elements as they are', () => {
    const b = bounds([{ x: 0, y: 40, w: 100, h: 20, rot: 90 }, { x: 10, y: 10, w: 5, h: 5 }]);
    expect([b.x, b.y, b.w, b.h].map(Math.round)).toEqual([10, 0, 50, 100]);
  });
});
