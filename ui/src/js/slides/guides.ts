// Lining up: a dragged element stops where its edges or middle meet those of
// the slide or of another element.
export interface Box {
  x: number;
  y: number;
  w: number;
  h: number;
  rot?: number;
}

// Snap is how much further to go, and the lines that were met.
export interface Snap {
  dx: number;
  dy: number;
  x: number[];
  y: number[];
}

export const NO_SNAP: Snap = { dx: 0, dy: 0, x: [], y: [] };

// bounds is the upright box around elements, turned ones as they are seen.
export function bounds(elements: Box[]): Box {
  let x1 = Infinity;
  let y1 = Infinity;
  let x2 = -Infinity;
  let y2 = -Infinity;
  for (const e of elements) {
    const a = ((e.rot ?? 0) * Math.PI) / 180;
    const cos = Math.abs(Math.cos(a));
    const sin = Math.abs(Math.sin(a));
    const w = (e.w * cos + e.h * sin) / 2;
    const h = (e.w * sin + e.h * cos) / 2;
    const cx = e.x + e.w / 2;
    const cy = e.y + e.h / 2;
    x1 = Math.min(x1, cx - w);
    x2 = Math.max(x2, cx + w);
    y1 = Math.min(y1, cy - h);
    y2 = Math.max(y2, cy + h);
  }
  return { x: x1, y: y1, w: x2 - x1, h: y2 - y1 };
}

const places = (from: number, size: number): number[] => [from, from + size / 2, from + size];

// nearest finds the smallest step that brings one of `own` onto a target.
function nearest(own: number[], targets: number[], reach: number): { by: number; at: number[] } {
  let by = Infinity;
  for (const o of own) for (const t of targets) if (Math.abs(t - o) < Math.abs(by)) by = t - o;
  if (Math.abs(by) > reach) return { by: 0, at: [] };
  const met = targets.filter((t) => own.some((o) => Math.abs(o + by - t) < 0.01));
  return { by, at: [...new Set(met)] };
}

const targetsOf = (others: Box[]): { x: number[]; y: number[] } => ({
  x: others.flatMap((b) => places(b.x, b.w)),
  y: others.flatMap((b) => places(b.y, b.h)),
});

export function snapMove(box: Box, dx: number, dy: number, others: Box[], reach: number): Snap {
  const t = targetsOf(others);
  const x = nearest(places(box.x + dx, box.w), t.x, reach);
  const y = nearest(places(box.y + dy, box.h), t.y, reach);
  return { dx: x.by, dy: y.by, x: x.at, y: y.at };
}

// snapEdges is for the sides a resize handle ("se", "n", ...) moves.
export function snapEdges(box: Box, handle: string, dx: number, dy: number, others: Box[], reach: number): Snap {
  const t = targetsOf(others);
  const side = (moves: boolean, at: number, targets: number[]): { by: number; at: number[] } =>
    moves ? nearest([at], targets, reach) : { by: 0, at: [] };
  const x = side(/[ew]/.test(handle), handle.includes('e') ? box.x + box.w + dx : box.x + dx, t.x);
  const y = side(/[ns]/.test(handle), handle.includes('s') ? box.y + box.h + dy : box.y + dy, t.y);
  return { dx: x.by, dy: y.by, x: x.at, y: y.at };
}
