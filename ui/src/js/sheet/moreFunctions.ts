// More Excel functions HyperFormula does not ship (see excelFunctions.ts for
// the first batch): regular expressions, TEXTSPLIT, matrix and regression
// functions, AGGREGATE, CONVERT, INDIRECT and the rest of Excel's catalogue
// that can be computed from the workbook alone. Registered as one plugin, so
// argument coercion, error values and autocomplete behave like built-ins.
import {
  ArraySize,
  CellError,
  ErrorType,
  FunctionArgumentType as T,
  FunctionPlugin,
  SimpleRangeValue,
} from 'hyperformula';
import { RE2JS } from 're2js';

// HyperFormula's interpreter types are not public; see excelFunctions.ts.
// eslint-disable-next-line @typescript-eslint/no-explicit-any
type Val = any;

const raw = (v: Val): Val => (v !== null && typeof v === 'object' && 'val' in v ? v.val : v);
const na = (m = 'Value not available.'): CellError => new CellError(ErrorType.NA, m);
const numErr = (m = 'Value out of range.'): CellError => new CellError(ErrorType.NUM, m);
const valErr = (m = 'Wrong type of argument.'): CellError => new CellError(ErrorType.VALUE, m);
const refErr = (m = 'Invalid reference.'): CellError => new CellError(ErrorType.REF, m);
const divZero = (m = 'Division by zero.'): CellError => new CellError(ErrorType.DIV_BY_ZERO, m);

const flat = (r: SimpleRangeValue): Val[] => r.valuesFromTopLeftCorner().map(raw);
const grid = (r: SimpleRangeValue): Val[][] => r.data.map((row) => row.map(raw));
const nums = (vs: Val[]): number[] => vs.filter((v) => typeof v === 'number');
const firstError = (vs: Val[]): CellError | undefined => vs.find((v) => v instanceof CellError) as CellError | undefined;
const isBlank = (v: Val): boolean => v === null || v === undefined || v === '' || typeof v === 'symbol';

const str = (v: Val): string => {
  const x = raw(v);
  if (typeof x === 'boolean') return x ? 'TRUE' : 'FALSE';
  if (typeof x === 'number' || typeof x === 'string') return String(x);
  return '';
};

const toArray = (data: Val[][]): SimpleRangeValue | CellError =>
  data.length === 0 || data[0].length === 0 ? na('Empty result.') : SimpleRangeValue.onlyValues(data);

// numbersOf collects the numbers of scalars and ranges, propagating the first
// error; text and booleans inside ranges are skipped, like SUM.
const numbersOf = (args: Val[]): number[] | CellError => {
  const out: number[] = [];
  for (const a of args) {
    if (a instanceof CellError) return a;
    if (a instanceof SimpleRangeValue) {
      const vs = flat(a);
      const err = firstError(vs);
      if (err) return err;
      out.push(...nums(vs));
    } else if (typeof raw(a) === 'number') out.push(raw(a));
  }
  return out;
};

const ERROR_TEXT: Partial<Record<ErrorType, string>> = {
  [ErrorType.DIV_BY_ZERO]: '#DIV/0!',
  [ErrorType.NA]: '#N/A',
  [ErrorType.NAME]: '#NAME?',
  [ErrorType.NUM]: '#NUM!',
  [ErrorType.REF]: '#REF!',
  [ErrorType.VALUE]: '#VALUE!',
};

// --- statistics shared by AGGREGATE, KURT, PERCENTRANK -----------------------

const sum = (xs: number[]): number => xs.reduce((a, b) => a + b, 0);
const mean = (xs: number[]): number => sum(xs) / xs.length;
const variance = (xs: number[], sample: boolean): number | CellError => {
  const n = xs.length;
  if (n < (sample ? 2 : 1)) return divZero();
  const m = mean(xs);
  return sum(xs.map((x) => (x - m) ** 2)) / (sample ? n - 1 : n);
};
const sorted = (xs: number[]): number[] => [...xs].sort((a, b) => a - b);
const median = (xs: number[]): number | CellError => {
  if (xs.length === 0) return numErr();
  const s = sorted(xs);
  const mid = s.length >> 1;
  return s.length % 2 ? s[mid] : (s[mid - 1] + s[mid]) / 2;
};
const percentileInc = (xs: number[], k: number): number | CellError => {
  if (xs.length === 0 || k < 0 || k > 1) return numErr();
  const s = sorted(xs);
  const h = (s.length - 1) * k;
  const lo = Math.floor(h);
  return lo + 1 < s.length ? s[lo] + (h - lo) * (s[lo + 1] - s[lo]) : s[lo];
};
const percentileExc = (xs: number[], k: number): number | CellError => {
  const n = xs.length;
  if (n === 0 || k <= 0 || k >= 1) return numErr();
  const h = (n + 1) * k;
  if (h < 1 || h > n) return numErr();
  const s = sorted(xs);
  const lo = Math.floor(h);
  return lo === n ? s[n - 1] : s[lo - 1] + (h - lo) * (s[lo] - s[lo - 1]);
};
const modeSngl = (xs: number[]): number | CellError => {
  const counts = new Map<number, number>();
  let best: number | undefined;
  let top = 1;
  for (const x of xs) {
    const c = (counts.get(x) ?? 0) + 1;
    counts.set(x, c);
    if (c > top) {
      top = c;
      best = x;
    }
  }
  return best === undefined ? na('No repeated value.') : best;
};

// erf / erfc to double precision: the Taylor series near zero, the continued
// fraction of erfc further out (where the series loses digits).
const erfc = (x: number): number => {
  if (x < 0) return 2 - erfc(-x);
  if (x < 2) return 1 - erfSeries(x);
  // Lentz's algorithm for erfc(x) = exp(-x^2)/sqrt(pi) * 1/(x + 1/2/(x + 1/(x + 3/2/(x + ...)))).
  const tiny = 1e-300;
  let f = x;
  let c = x;
  let d = 0;
  for (let i = 1; i < 300; i++) {
    const a = i / 2;
    d = x + a * d;
    d = d === 0 ? tiny : d;
    c = x + a / c;
    c = c === 0 ? tiny : c;
    d = 1 / d;
    const delta = c * d;
    f *= delta;
    if (Math.abs(delta - 1) < 1e-16) break;
  }
  return Math.exp(-x * x) / Math.sqrt(Math.PI) / f;
};
const erfSeries = (x: number): number => {
  let term = x;
  let total = x;
  for (let n = 1; n < 200; n++) {
    term *= (-x * x) / n;
    const add = term / (2 * n + 1);
    total += add;
    if (Math.abs(add) < 1e-17 * Math.abs(total)) break;
  }
  return (2 / Math.sqrt(Math.PI)) * total;
};
const erf = (x: number): number => (Math.abs(x) < 2 ? erfSeries(x) : 1 - erfc(x));

// --- matrices ------------------------------------------------------------------

const square = (r: SimpleRangeValue): number[][] | CellError => {
  const g = grid(r);
  const err = firstError(g.flat());
  if (err) return err;
  if (g.length === 0 || g.some((row) => row.length !== g.length)) return valErr('The matrix must be square.');
  if (g.flat().some((v) => typeof v !== 'number')) return valErr('The matrix must hold numbers only.');
  return g as number[][];
};

// lu decomposes a copy of m with partial pivoting: the determinant and the
// inverse both come from it.
const determinant = (m: number[][]): number => {
  const a = m.map((row) => [...row]);
  const n = a.length;
  let det = 1;
  for (let c = 0; c < n; c++) {
    let p = c;
    for (let r = c + 1; r < n; r++) if (Math.abs(a[r][c]) > Math.abs(a[p][c])) p = r;
    if (a[p][c] === 0) return 0;
    if (p !== c) {
      [a[p], a[c]] = [a[c], a[p]];
      det = -det;
    }
    det *= a[c][c];
    for (let r = c + 1; r < n; r++) {
      const f = a[r][c] / a[c][c];
      for (let k = c; k < n; k++) a[r][k] -= f * a[c][k];
    }
  }
  return det;
};

const inverse = (m: number[][]): number[][] | null => {
  const n = m.length;
  // A pivot counts as zero relative to the size of the entries.
  const scale = m.reduce((acc, row) => row.reduce((b, v) => Math.max(b, Math.abs(v)), acc), 0);
  const a = m.map((row, i) => [...row, ...Array.from({ length: n }, (_, j) => (i === j ? 1 : 0))]);
  for (let c = 0; c < n; c++) {
    let p = c;
    for (let r = c + 1; r < n; r++) if (Math.abs(a[r][c]) > Math.abs(a[p][c])) p = r;
    if (Math.abs(a[p][c]) <= 1e-14 * scale) return null;
    [a[p], a[c]] = [a[c], a[p]];
    const d = a[c][c];
    for (let k = 0; k < 2 * n; k++) a[c][k] /= d;
    for (let r = 0; r < n; r++) {
      if (r === c) continue;
      const f = a[r][c];
      if (f !== 0) for (let k = 0; k < 2 * n; k++) a[r][k] -= f * a[c][k];
    }
  }
  return a.map((row) => row.slice(n));
};

// --- regression (LINEST, LOGEST, TREND, GROWTH) --------------------------------

interface Fit {
  // coef[0] is the intercept, coef[1..] the slopes for the x columns.
  coef: number[];
  se: number[];
  r2: number;
  sey: number;
  f: number;
  df: number;
  ssreg: number;
  ssresid: number;
}

// design builds the x columns from known_x (or 1..n when absent): a single
// row or column of y pairs with x columns as observations.
const design = (ys: number[], yShape: [number, number], xr: SimpleRangeValue | undefined): number[][] | CellError => {
  const n = ys.length;
  if (xr === undefined) return Array.from({ length: n }, (_, i) => [i + 1]);
  const g = grid(xr);
  const err = firstError(g.flat());
  if (err) return err;
  if (g.flat().some((v) => typeof v !== 'number')) return valErr('known_x must hold numbers only.');
  const rows = g.length;
  const cols = g[0]?.length ?? 0;
  const [yRows, yCols] = yShape;
  if (yCols === 1 && rows === n) return g as number[][]; // y in a column: x columns
  if (yRows === 1 && cols === n) return Array.from({ length: n }, (_, i) => g.map((row) => row[i]) as number[]);
  if (rows * cols === n && (rows === 1 || cols === 1)) return (g.flat() as number[]).map((x) => [x]);
  return refErr('known_y and known_x do not fit together.');
};

const fit = (ys: number[], xs: number[][], withConst: boolean): Fit | CellError => {
  const n = ys.length;
  const k = xs[0].length;
  const p = k + (withConst ? 1 : 0);
  if (n < p || n === 0) return numErr('Not enough data points.');
  // Normal equations on centred and scaled columns: dates or tiny values in
  // x keep their precision that way.
  const centre = Array.from({ length: k }, (_, j) => (withConst ? mean(xs.map((r) => r[j])) : 0));
  const scale = centre.map((c, j) => Math.sqrt(sum(xs.map((r) => (r[j] - c) ** 2))));
  if (scale.some((v) => v === 0)) return numErr('The x values are collinear.');
  const z = xs.map((r) => r.map((x, j) => (x - centre[j]) / scale[j]));
  const my = mean(ys);
  const y0 = withConst ? my : 0;
  const xtx = Array.from({ length: k }, (_, a) => Array.from({ length: k }, (_, b) => sum(z.map((r) => r[a] * r[b]))));
  const xty = Array.from({ length: k }, (_, a) => sum(z.map((r, i) => r[a] * (ys[i] - y0))));
  const inv = inverse(xtx);
  if (inv === null) return numErr('The x values are collinear.');
  const slopes = inv.map((r, a) => sum(r.map((v, j) => v * xty[j])) / scale[a]);
  const coef = [withConst ? my - sum(slopes.map((b, j) => b * centre[j])) : 0, ...slopes];
  const predict = (i: number): number => xs[i].reduce((acc, x, j) => acc + x * coef[j + 1], coef[0]);
  let ssresid = 0;
  let sstot = 0;
  for (let i = 0; i < n; i++) {
    ssresid += (ys[i] - predict(i)) ** 2;
    sstot += withConst ? (ys[i] - my) ** 2 : ys[i] ** 2;
  }
  const df = n - p;
  const ssreg = sstot - ssresid;
  const r2 = sstot === 0 ? 1 : ssreg / sstot;
  const sey = df > 0 ? Math.sqrt(ssresid / df) : 0;
  const s2 = df > 0 ? ssresid / df : 0;
  const shift = centre.map((c, j) => c / scale[j]);
  const se0 = withConst ? Math.sqrt(s2 * (1 / n + sum(shift.map((u, a) => u * sum(shift.map((v, b) => v * inv[a][b])))))) : 0;
  const se = [se0, ...inv.map((r, a) => Math.sqrt(Math.max(0, r[a]) * s2) / scale[a])];
  const f = df > 0 && ssresid > 0 ? ssreg / k / (ssresid / df) : Number.POSITIVE_INFINITY;
  return { coef, se, r2, sey, f, df, ssreg, ssresid };
};

const yValues = (r: SimpleRangeValue, log: boolean): { ys: number[]; shape: [number, number] } | CellError => {
  const g = grid(r);
  const vs = g.flat();
  const err = firstError(vs);
  if (err) return err;
  if (vs.some((v) => typeof v !== 'number')) return valErr('known_y must hold numbers only.');
  if (log && vs.some((v) => v <= 0)) return numErr('known_y must be positive.');
  const ys = (vs as number[]).map((v) => (log ? Math.log(v) : v));
  return { ys, shape: [g.length, g[0]?.length ?? 0] };
};

// --- CONVERT ---------------------------------------------------------------------

// Units: [category, factor to the category's base unit, accepts SI prefixes,
// accepts binary prefixes]. Temperature is converted separately.
const UNITS: Record<string, [string, number, boolean, boolean?]> = {
  // mass (base: gram)
  g: ['mass', 1, true], sg: ['mass', 14593.90294, false], lbm: ['mass', 453.59237, false],
  u: ['mass', 1.66053906660e-24, true], ozm: ['mass', 28.349523125, false], grain: ['mass', 0.06479891, false],
  cwt: ['mass', 45359.237, false], shweight: ['mass', 45359.237, false], uk_cwt: ['mass', 50802.34544, false],
  lcwt: ['mass', 50802.34544, false], hweight: ['mass', 50802.34544, false], stone: ['mass', 6350.29318, false],
  ton: ['mass', 907184.74, false], uk_ton: ['mass', 1016046.9088, false], LTON: ['mass', 1016046.9088, false],
  brton: ['mass', 1016046.9088, false],
  // distance (base: metre)
  m: ['distance', 1, true], mi: ['distance', 1609.344, false], Nmi: ['distance', 1852, false],
  in: ['distance', 0.0254, false], ft: ['distance', 0.3048, false], yd: ['distance', 0.9144, false],
  ang: ['distance', 1e-10, true], ell: ['distance', 1.143, false], ly: ['distance', 9460730472580800, true],
  parsec: ['distance', 30856775814671916, true], pc: ['distance', 30856775814671916, true],
  Picapt: ['distance', 0.0254 / 72, false], Pica: ['distance', 0.0254 / 72, false], pica: ['distance', 0.0254 / 6, false],
  survey_mi: ['distance', 1609.3472186944373, false],
  // time (base: second)
  yr: ['time', 31557600, false], day: ['time', 86400, false], d: ['time', 86400, false],
  hr: ['time', 3600, false], mn: ['time', 60, false], min: ['time', 60, false], sec: ['time', 1, true], s: ['time', 1, true],
  // pressure (base: pascal)
  Pa: ['pressure', 1, true], p: ['pressure', 1, true], atm: ['pressure', 101325, true], at: ['pressure', 101325, true],
  mmHg: ['pressure', 133.322, true], psi: ['pressure', 6894.757293168361, false], Torr: ['pressure', 101325 / 760, false],
  // force (base: newton)
  N: ['force', 1, true], dyn: ['force', 1e-5, true], dy: ['force', 1e-5, true], lbf: ['force', 4.4482216152605, false],
  pond: ['force', 0.00980665, true],
  // energy (base: joule)
  J: ['energy', 1, true], e: ['energy', 1e-7, true], c: ['energy', 4.184, true], cal: ['energy', 4.1868, true],
  eV: ['energy', 1.602176634e-19, true], ev: ['energy', 1.602176634e-19, true], HPh: ['energy', 2684519.537696172792, false],
  hh: ['energy', 2684519.537696172792, false], Wh: ['energy', 3600, true], wh: ['energy', 3600, true],
  flb: ['energy', 0.0421401100938048, false], BTU: ['energy', 1055.05585262, false], btu: ['energy', 1055.05585262, false],
  // power (base: watt)
  HP: ['power', 745.69987158227022, false], h: ['power', 745.69987158227022, false], PS: ['power', 735.49875, false],
  W: ['power', 1, true], w: ['power', 1, true],
  // magnetism (base: tesla)
  T: ['magnetism', 1, true], ga: ['magnetism', 1e-4, true],
  // volume (base: cubic metre)
  tsp: ['volume', 4.92892159375e-6, false], tspm: ['volume', 5e-6, false], tbs: ['volume', 1.478676478125e-5, false],
  oz: ['volume', 2.95735295625e-5, false], cup: ['volume', 2.365882365e-4, false], pt: ['volume', 4.73176473e-4, false],
  us_pt: ['volume', 4.73176473e-4, false], uk_pt: ['volume', 5.6826125e-4, false], qt: ['volume', 9.46352946e-4, false],
  uk_qt: ['volume', 1.1365225e-3, false], gal: ['volume', 3.785411784e-3, false], uk_gal: ['volume', 4.54609e-3, false],
  l: ['volume', 1e-3, true], L: ['volume', 1e-3, true], lt: ['volume', 1e-3, true], ang3: ['volume', 1e-30, true],
  barrel: ['volume', 0.158987294928, false], bushel: ['volume', 0.03523907016688, false], ft3: ['volume', 0.028316846592, false],
  in3: ['volume', 1.6387064e-5, false], ly3: ['volume', 8.46786664623715e47, false], m3: ['volume', 1, true],
  mi3: ['volume', 4168181825.440579584, false], yd3: ['volume', 0.764554857984, false], Nmi3: ['volume', 6352182208, false],
  MTON: ['volume', 1.13267386368, false], GRT: ['volume', 2.8316846592, false], regton: ['volume', 2.8316846592, false],
  // area (base: square metre)
  uk_acre: ['area', 4046.8564224, false], us_acre: ['area', 4046.872609874252, false], ang2: ['area', 1e-20, true],
  ar: ['area', 100, true], ft2: ['area', 0.09290304, false], ha: ['area', 10000, false], in2: ['area', 6.4516e-4, false],
  ly2: ['area', 8.95054210748189e31, false], m2: ['area', 1, true], Morgen: ['area', 2500, false],
  mi2: ['area', 2589988.110336, false], Nmi2: ['area', 3429904, false], Picapt2: ['area', (0.0254 / 72) ** 2, false],
  yd2: ['area', 0.83612736, false],
  // information (base: bit)
  bit: ['information', 1, true, true], byte: ['information', 8, true, true],
  // speed (base: metre per second)
  admkn: ['speed', 0.514773333, false], kn: ['speed', 1852 / 3600, false], 'm/h': ['speed', 1 / 3600, true],
  'm/hr': ['speed', 1 / 3600, true], 'm/s': ['speed', 1, true], 'm/sec': ['speed', 1, true], mph: ['speed', 0.44704, false],
};

const SI_PREFIX: Record<string, number> = {
  Y: 1e24, Z: 1e21, E: 1e18, P: 1e15, T: 1e12, G: 1e9, M: 1e6, k: 1e3, h: 1e2, da: 1e1, e: 1e1,
  d: 1e-1, c: 1e-2, m: 1e-3, u: 1e-6, n: 1e-9, p: 1e-12, f: 1e-15, a: 1e-18, z: 1e-21, y: 1e-24,
};
const BIN_PREFIX: Record<string, number> = {
  ki: 2 ** 10, Mi: 2 ** 20, Gi: 2 ** 30, Ti: 2 ** 40, Pi: 2 ** 50, Ei: 2 ** 60, Zi: 2 ** 70, Yi: 2 ** 80,
};
const TEMPS = ['C', 'cel', 'F', 'fah', 'K', 'kel', 'Rank', 'Reau'];

const unitOf = (name: string): { cat: string; factor: number } | null => {
  if (TEMPS.includes(name)) return { cat: 'temperature', factor: 1 };
  const direct = UNITS[name];
  if (direct) return { cat: direct[0], factor: direct[1] };
  for (const [p, f] of Object.entries(BIN_PREFIX)) {
    const u = name.startsWith(p) ? UNITS[name.slice(p.length)] : undefined;
    if (u?.[3]) return { cat: u[0], factor: u[1] * f };
  }
  for (const [p, f] of Object.entries(SI_PREFIX)) {
    const base = name.startsWith(p) ? name.slice(p.length) : '';
    const u = UNITS[base];
    if (u?.[2]) {
      // Prefixed squared/cubed units scale by the power of the prefix.
      const power = /2$/.test(base) && u[0] === 'area' ? 2 : /3$/.test(base) && u[0] === 'volume' ? 3 : 1;
      return { cat: u[0], factor: u[1] * f ** power };
    }
  }
  return null;
};

const toKelvin = (v: number, u: string): number => {
  switch (u) {
    case 'C':
    case 'cel':
      return v + 273.15;
    case 'F':
    case 'fah':
      return ((v - 32) * 5) / 9 + 273.15;
    case 'Rank':
      return (v * 5) / 9;
    case 'Reau':
      return v * 1.25 + 273.15;
    default:
      return v;
  }
};
const fromKelvin = (k: number, u: string): number => {
  switch (u) {
    case 'C':
    case 'cel':
      return k - 273.15;
    case 'F':
    case 'fah':
      return ((k - 273.15) * 9) / 5 + 32;
    case 'Rank':
      return (k * 9) / 5;
    case 'Reau':
      return (k - 273.15) * 0.8;
    default:
      return k;
  }
};

// --- EUROCONVERT --------------------------------------------------------------------

// The fixed conversion rates of the euro member currencies and how many
// decimals each is rounded to.
const EURO: Record<string, [number, number]> = {
  EUR: [1, 2], BEF: [40.3399, 0], LUF: [40.3399, 0], DEM: [1.95583, 2], ESP: [166.386, 0], FRF: [6.55957, 2],
  IEP: [0.787564, 2], ITL: [1936.27, 0], NLG: [2.20371, 2], ATS: [13.7603, 2], PTE: [200.482, 2], FIM: [5.94573, 2],
  GRD: [340.75, 2], SIT: [239.64, 2], CYP: [0.585274, 2], MTL: [0.4293, 2], SKK: [30.126, 2], EEK: [15.6466, 2],
  LVL: [0.702804, 2], LTL: [3.4528, 2], HRK: [7.5345, 2],
};

// --- BAHTTEXT ------------------------------------------------------------------------

const THAI_DIGITS = ['ศูนย์', 'หนึ่ง', 'สอง', 'สาม', 'สี่', 'ห้า', 'หก', 'เจ็ด', 'แปด', 'เก้า'];
const THAI_PLACES = ['', 'สิบ', 'ร้อย', 'พัน', 'หมื่น', 'แสน'];

// thaiBelowMillion spells 1..999999.
const thaiBelowMillion = (n: number): string => {
  const digits = String(n).split('').map(Number);
  let out = '';
  digits.forEach((d, i) => {
    const place = digits.length - 1 - i;
    if (d === 0) return;
    if (place === 0 && d === 1 && digits.length > 1) out += 'เอ็ด';
    else if (place === 1 && d === 1) out += 'สิบ';
    else if (place === 1 && d === 2) out += 'ยี่สิบ';
    else out += THAI_DIGITS[d] + THAI_PLACES[place];
  });
  return out;
};

const thaiNumber = (n: number): string => {
  if (n === 0) return THAI_DIGITS[0];
  let out = '';
  const millions = Math.floor(n / 1e6);
  if (millions > 0) out += thaiNumber(millions) + 'ล้าน';
  const rest = n % 1e6;
  if (rest > 0) out += thaiBelowMillion(rest);
  return out;
};

// --- INDIRECT --------------------------------------------------------------------------

const colIndex = (letters: string): number =>
  letters.toUpperCase().split('').reduce((acc, ch) => acc * 26 + ch.charCodeAt(0) - 64, 0) - 1;

interface Ref {
  sheet?: string;
  r0: number;
  c0: number;
  r1: number;
  c1: number;
}

// parseRef reads an A1 (or, with a1 = false, R1C1) reference: a cell or a
// rectangle, optionally on a named sheet ('My sheet'!A1).
const parseRef = (text: string, a1: boolean, here: { row: number; col: number }): Ref | null => {
  let t = text.trim();
  let sheet: string | undefined;
  const bang = t.lastIndexOf('!');
  if (bang >= 0) {
    sheet = t.slice(0, bang);
    if (sheet.startsWith("'") && sheet.endsWith("'")) sheet = sheet.slice(1, -1).replace(/''/g, "'");
    t = t.slice(bang + 1);
  }
  const parts = t.split(':');
  if (parts.length > 2) return null;
  const cells: Array<[number, number]> = [];
  for (const p of parts) {
    if (a1) {
      const m = /^\$?([A-Za-z]{1,3})\$?([0-9]{1,7})$/.exec(p);
      if (!m) return null;
      cells.push([Number(m[2]) - 1, colIndex(m[1])]);
    } else {
      const m = /^[Rr](\[-?\d+\]|\d+)?[Cc](\[-?\d+\]|\d+)?$/.exec(p);
      if (!m) return null;
      const part = (s: string | undefined, base: number): number =>
        s === undefined ? base : s.startsWith('[') ? base + Number(s.slice(1, -1)) : Number(s) - 1;
      cells.push([part(m[1], here.row), part(m[2], here.col)]);
    }
  }
  const [a, b] = [cells[0], cells[cells.length - 1]];
  if (cells.some(([r, c]) => r < 0 || c < 0)) return null;
  return { sheet, r0: Math.min(a[0], b[0]), c0: Math.min(a[1], b[1]), r1: Math.max(a[0], b[0]), c1: Math.max(a[1], b[1]) };
};

// The largest array a function here reads or returns. Formulas are evaluated
// synchronously in every reader's browser, so one must not be able to fill
// the tab's memory.
const MAX_ARRAY_CELLS = 100_000;
const tooLarge = (rows: number, cols: number): CellError | undefined =>
  rows * cols > MAX_ARRAY_CELLS ? numErr('The array is too large.') : undefined;

// --- regular expressions -----------------------------------------------------------

// Patterns come from the workbook, so they run on RE2, which matches in
// linear time: JavaScript's own RegExp can be made to backtrack for ever.
// RE2 has no lookaround and no backreferences; such patterns are #VALUE!.
interface Match {
  start: number;
  end: number;
  groups: Array<string | null>;
}

const compileRegex = (pattern: string, caseSensitivity: number): RE2JS | CellError => {
  try {
    return RE2JS.compile(pattern, caseSensitivity === 1 ? RE2JS.CASE_INSENSITIVE : 0);
  } catch {
    return valErr('Invalid regular expression.');
  }
};

const matches = (re: RE2JS, text: string, limit = Infinity): Match[] => {
  const m = re.matcher(text);
  const out: Match[] = [];
  while (out.length < limit && m.find()) {
    out.push({
      start: m.start(),
      end: m.end(),
      groups: Array.from({ length: m.groupCount() + 1 }, (_, i) => m.group(i)),
    });
  }
  return out;
};

// expand fills $1, ${1} and $0 of a replacement with a match's groups; $$ is
// a dollar sign.
const expand = (replacement: string, m: Match): string =>
  replacement.replace(/\$(?:\$|(\d{1,2})|\{(\d{1,2})\})/g, (whole, a?: string, b?: string) => {
    if (whole === '$$') return '$';
    const n = Number(a ?? b);
    return n < m.groups.length ? m.groups[n] ?? '' : whole;
  });

// --- binomial distribution ---------------------------------------------------------

const LN_FACT: number[] = [0];
for (let i = 1; i < 256; i++) LN_FACT.push(LN_FACT[i - 1] + Math.log(i));
// lnFact is ln(n!): a table, then Stirling's series.
const lnFact = (n: number): number =>
  n < LN_FACT.length
    ? LN_FACT[n]
    : (n + 0.5) * Math.log(n) - n + 0.5 * Math.log(2 * Math.PI) + 1 / (12 * n) - 1 / (360 * n ** 3) + 1 / (1260 * n ** 5);

export class MoreFunctionsPlugin extends FunctionPlugin {
  // --- text -----------------------------------------------------------------------

  regextest(ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata('REGEXTEST'), (text: string, pattern: string, cs: number) => {
      const re = compileRegex(pattern, cs);
      return re instanceof CellError ? re : matches(re, text, 1).length > 0;
    });
  }

  regexextract(ast: Val, state: Val): Val {
    return this.runFunction(
      ast.args,
      state,
      this.metadata('REGEXEXTRACT'),
      (text: string, pattern: string, mode: number, cs: number) => {
        if (mode !== 0 && mode !== 1 && mode !== 2) return valErr('return_mode must be 0, 1 or 2.');
        const re = compileRegex(pattern, cs);
        if (re instanceof CellError) return re;
        const found = matches(re, text, mode === 1 ? MAX_ARRAY_CELLS : 1);
        if (found.length === 0) return na('No match.');
        if (mode === 1) return toArray(found.map((m) => [m.groups[0] ?? '']));
        if (mode === 0) return found[0].groups[0] ?? '';
        const groups = found[0].groups.slice(1);
        return groups.length > 0 ? toArray([groups.map((g) => g ?? '')]) : na('No capture groups.');
      },
    );
  }

  regexreplace(ast: Val, state: Val): Val {
    return this.runFunction(
      ast.args,
      state,
      this.metadata('REGEXREPLACE'),
      (text: string, pattern: string, replacement: string, occurrence: number, cs: number) => {
        const re = compileRegex(pattern, cs);
        if (re instanceof CellError) return re;
        const n = Math.trunc(occurrence);
        const all = matches(re, text);
        const chosen = n === 0 ? all : all.slice(n > 0 ? n - 1 : all.length + n).slice(0, 1);
        if (n < 0 && all.length + n < 0) return text;
        let out = '';
        let at = 0;
        for (const m of chosen) {
          out += text.slice(at, m.start) + expand(replacement, m);
          at = m.end;
        }
        return out + text.slice(at);
      },
    );
  }

  textsplit(ast: Val, state: Val): Val {
    return this.runFunction(
      ast.args,
      state,
      this.metadata('TEXTSPLIT'),
      (text: string, colDelim: Val, rowDelim: Val, ignoreEmpty: boolean, matchMode: number, padWith: Val) => {
        const delims = (d: Val): string[] => {
          if (d === undefined) return [];
          const list = d instanceof SimpleRangeValue ? flat(d).map(str) : [str(d)];
          return list.filter((s) => s !== '');
        };
        const cols = delims(colDelim);
        const rowsD = delims(rowDelim);
        if (cols.length === 0 && rowsD.length === 0) return valErr('A delimiter is needed.');
        const splitter = (ds: string[]): RegExp | null =>
          ds.length === 0
            ? null
            : new RegExp(ds.map((d) => d.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')).join('|'), matchMode === 1 ? 'i' : '');
        const rowRe = splitter(rowsD);
        const colRe = splitter(cols);
        let rows = rowRe ? text.split(rowRe) : [text];
        if (ignoreEmpty) rows = rows.filter((r) => r !== '');
        const table = rows.map((r) => {
          const cells = colRe ? r.split(colRe) : [r];
          return ignoreEmpty ? cells.filter((c) => c !== '') : cells;
        });
        const width = Math.max(1, ...table.map((r) => r.length));
        const large = tooLarge(table.length, width);
        if (large) return large;
        const filler = padWith === undefined ? na() : raw(padWith);
        return toArray(table.map((r) => (r.length < width ? [...r, ...new Array(width - r.length).fill(filler)] : r)));
      },
    );
  }

  private static valueText(v: Val, strict: boolean): string {
    const x = raw(v);
    if (x instanceof CellError) return ERROR_TEXT[x.type] ?? `#${x.type}`;
    if (typeof x === 'string') return strict ? `"${x.replace(/"/g, '""')}"` : x;
    return str(x);
  }

  valuetotext(ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata('VALUETOTEXT'), (v: Val, format: number) => {
      if (format !== 0 && format !== 1) return valErr('format must be 0 or 1.');
      return MoreFunctionsPlugin.valueText(v, format === 1);
    });
  }

  arraytotext(ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata('ARRAYTOTEXT'), (v: Val, format: number) => {
      if (format !== 0 && format !== 1) return valErr('format must be 0 or 1.');
      const strict = format === 1;
      const g = v instanceof SimpleRangeValue ? grid(v) : [[raw(v)]];
      if (!strict) return g.flat().map((x) => MoreFunctionsPlugin.valueText(x, false)).join(', ');
      return `{${g.map((row) => row.map((x) => MoreFunctionsPlugin.valueText(x, true)).join(',')).join(';')}}`;
    });
  }

  encodeurl(ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata('ENCODEURL'), (text: string) =>
      encodeURIComponent(text).replace(/[!'()*]/g, (c) => `%${c.charCodeAt(0).toString(16).toUpperCase()}`),
    );
  }

  // ASC turns full-width (double-byte) characters into half-width ones;
  // DBCS / JIS do the reverse.
  asc(ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata('ASC'), (text: string) =>
      text.replace(/[\uFF01-\uFF5E]/g, (c) => String.fromCharCode(c.charCodeAt(0) - 0xfee0)).replace(/\u3000/g, ' '),
    );
  }

  dbcs(ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata('DBCS'), (text: string) =>
      text.replace(/[\u0021-\u007E]/g, (c) => String.fromCharCode(c.charCodeAt(0) + 0xfee0)).replace(/ /g, '\u3000'),
    );
  }

  bahttext(ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata('BAHTTEXT'), (n: number) => {
      const neg = n < 0;
      const satang = Math.round(Math.abs(n) * 100);
      const baht = Math.floor(satang / 100);
      const rest = satang % 100;
      let out = neg ? 'ลบ' : '';
      if (baht > 0 || rest === 0) out += `${thaiNumber(baht)}บาท`;
      out += rest === 0 ? 'ถ้วน' : `${thaiNumber(rest)}สตางค์`;
      return out;
    });
  }

  // The byte-counting text functions: Excel counts double-byte characters
  // twice only when a DBCS language (Japanese, Chinese, Korean) is the
  // default editing language; otherwise, as here, they work like LEN, LEFT,
  // RIGHT, MID, FIND, SEARCH and REPLACE.
  lenb(ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata('LENB'), (t: string) => [...t].length);
  }

  leftb(ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata('LEFTB'), (t: string, n: number) =>
      n < 0 ? valErr() : [...t].slice(0, Math.trunc(n)).join(''),
    );
  }

  rightb(ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata('RIGHTB'), (t: string, n: number) => {
      if (n < 0) return valErr();
      const chars = [...t];
      return chars.slice(Math.max(0, chars.length - Math.trunc(n))).join('');
    });
  }

  midb(ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata('MIDB'), (t: string, start: number, n: number) =>
      start < 1 || n < 0 ? valErr() : [...t].slice(Math.trunc(start) - 1, Math.trunc(start) - 1 + Math.trunc(n)).join(''),
    );
  }

  private static findIn(needle: string, hay: string, start: number, ignoreCase: boolean, wildcards: boolean): number | CellError {
    const s = Math.trunc(start);
    const chars = [...hay];
    if (s < 1 || s > chars.length + 1) return valErr();
    const rest = chars.slice(s - 1).join('');
    let at: number;
    if (wildcards && /[*?~]/.test(needle)) {
      let re = '';
      for (let i = 0; i < needle.length; i++) {
        const ch = needle[i];
        if (ch === '~' && i + 1 < needle.length) re += needle[++i].replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
        else if (ch === '*') re += '[\\s\\S]*';
        else if (ch === '?') re += '[\\s\\S]';
        else re += ch.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
      }
      const m = new RegExp(re, 'iu').exec(rest);
      at = m === null ? -1 : [...rest.slice(0, m.index)].length;
    } else {
      const idx = ignoreCase ? rest.toLowerCase().indexOf(needle.toLowerCase()) : rest.indexOf(needle);
      at = idx < 0 ? -1 : [...rest.slice(0, idx)].length;
    }
    return at < 0 ? valErr('Text not found.') : s + at;
  }

  findb(ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata('FINDB'), (needle: string, hay: string, start: number) =>
      MoreFunctionsPlugin.findIn(needle, hay, start, false, false),
    );
  }

  searchb(ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata('SEARCHB'), (needle: string, hay: string, start: number) =>
      MoreFunctionsPlugin.findIn(needle, hay, start, true, true),
    );
  }

  replaceb(ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata('REPLACEB'), (t: string, start: number, n: number, with_: string) => {
      if (start < 1 || n < 0) return valErr();
      const chars = [...t];
      const s = Math.trunc(start) - 1;
      return [...chars.slice(0, s), with_, ...chars.slice(s + Math.trunc(n))].join('');
    });
  }

  // --- math -------------------------------------------------------------------------

  erfprecise(ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata('ERF.PRECISE'), (x: number) => erf(x));
  }

  erfcprecise(ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata('ERFC.PRECISE'), (x: number) => erfc(x));
  }

  mdeterm(ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata('MDETERM'), (m: SimpleRangeValue) => {
      const sq = square(m);
      return sq instanceof CellError ? sq : determinant(sq);
    });
  }

  minverse(ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata('MINVERSE'), (m: SimpleRangeValue) => {
      const sq = square(m);
      if (sq instanceof CellError) return sq;
      const inv = inverse(sq);
      return inv === null ? numErr('The matrix is singular.') : toArray(inv);
    });
  }

  munit(ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata('MUNIT'), (n: number) => {
      const size = Math.trunc(n);
      if (size < 1) return valErr('The size must be at least 1.');
      const large = tooLarge(size, size);
      if (large) return large;
      return toArray(Array.from({ length: size }, (_, i) => Array.from({ length: size }, (_, j) => (i === j ? 1 : 0))));
    });
  }

  percentof(ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata('PERCENTOF'), (subset: Val, all: Val) => {
      const part = numbersOf([subset]);
      const whole = numbersOf([all]);
      if (part instanceof CellError) return part;
      if (whole instanceof CellError) return whole;
      const total = sum(whole);
      return total === 0 ? divZero() : sum(part) / total;
    });
  }

  gestep(ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata('GESTEP'), (n: number, step: number) => (n >= step ? 1 : 0));
  }

  // AGGREGATE(function_num, options, ref1, [ref2|k]): options 2, 3, 6 and 7
  // ignore error values. Hidden rows and nested SUBTOTAL/AGGREGATE (the other
  // option bits) do not exist in this grid's formulas, so they change nothing.
  aggregate(ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata('AGGREGATE'), (fn: number, options: number, ...refs: Val[]) => {
      const f = Math.trunc(fn);
      const opt = Math.trunc(options);
      if (f < 1 || f > 19 || opt < 0 || opt > 7) return valErr('Unknown function or option.');
      const skipErrors = opt === 2 || opt === 3 || opt === 6 || opt === 7;
      let k: number | undefined;
      let inputs = refs;
      if (f >= 14) {
        if (refs.length < 2) return valErr('This function needs k.');
        k = Number(raw(refs[refs.length - 1]));
        if (!Number.isFinite(k)) return valErr('k must be a number.');
        inputs = refs.slice(0, -1);
      }
      const values: Val[] = [];
      for (const r of inputs) {
        for (const v of r instanceof SimpleRangeValue ? flat(r) : [raw(r)]) {
          if (v instanceof CellError) {
            if (skipErrors) continue;
            return v;
          }
          values.push(v);
        }
      }
      const xs = nums(values);
      const pick = (sortedXs: number[], i: number): number | CellError => {
        const at = Math.ceil(i) - 1;
        return at < 0 || at >= sortedXs.length ? numErr() : sortedXs[at];
      };
      switch (f) {
        case 1:
          return xs.length ? mean(xs) : divZero();
        case 2:
          return xs.length;
        case 3:
          return values.filter((v) => !isBlank(v)).length;
        case 4:
          return xs.length ? xs.reduce((a, b) => Math.max(a, b)) : 0;
        case 5:
          return xs.length ? xs.reduce((a, b) => Math.min(a, b)) : 0;
        case 6:
          return xs.reduce((a, b) => a * b, xs.length ? 1 : 0);
        case 7:
        case 8: {
          const v = variance(xs, f === 7);
          return v instanceof CellError ? v : Math.sqrt(v);
        }
        case 9:
          return sum(xs);
        case 10:
        case 11:
          return variance(xs, f === 10);
        case 12:
          return median(xs);
        case 13:
          return modeSngl(xs);
        case 14:
          return pick(sorted(xs).reverse(), k as number);
        case 15:
          return pick(sorted(xs), k as number);
        case 16:
          return percentileInc(xs, k as number);
        case 17:
          return Number.isInteger(k) && (k as number) >= 0 && (k as number) <= 4 ? percentileInc(xs, (k as number) / 4) : numErr();
        case 18:
          return percentileExc(xs, k as number);
        default:
          return Number.isInteger(k) && (k as number) >= 1 && (k as number) <= 3 ? percentileExc(xs, (k as number) / 4) : numErr();
      }
    });
  }

  // --- statistics -------------------------------------------------------------------

  kurt(ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata('KURT'), (...args: Val[]) => {
      const xs = numbersOf(args);
      if (xs instanceof CellError) return xs;
      const n = xs.length;
      if (n < 4) return divZero();
      const v = variance(xs, true);
      if (v instanceof CellError || v === 0) return divZero();
      const m = mean(xs);
      const s = Math.sqrt(v);
      const m4 = sum(xs.map((x) => ((x - m) / s) ** 4));
      return ((n * (n + 1)) / ((n - 1) * (n - 2) * (n - 3))) * m4 - (3 * (n - 1) ** 2) / ((n - 2) * (n - 3));
    });
  }

  private static percentRank(xs: number[], x: number, sig: number, exclusive: boolean): number | CellError {
    if (xs.length === 0) return numErr();
    const digits = Math.trunc(sig);
    if (digits < 1) return numErr('significance must be at least 1.');
    const s = sorted(xs);
    if (x < s[0] || x > s[s.length - 1]) return na('x is outside the data.');
    const n = s.length;
    const rankAt = (v: number): number => {
      const below = s.filter((y) => y < v).length;
      return exclusive ? (below + 1) / (n + 1) : n === 1 ? 1 : below / (n - 1);
    };
    let rank: number;
    if (s.includes(x)) rank = rankAt(x);
    else {
      // Between two data points: interpolate.
      const i = s.findIndex((y) => y > x);
      const lo = s[i - 1];
      const hi = s[i];
      rank = rankAt(lo) + ((x - lo) / (hi - lo)) * (rankAt(hi) - rankAt(lo));
    }
    const scale = 10 ** digits;
    return Math.floor(rank * scale + 1e-9) / scale;
  }

  percentrankinc(ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata('PERCENTRANK.INC'), (r: SimpleRangeValue, x: number, sig: number) => {
      const vs = flat(r);
      const err = firstError(vs);
      return err ?? MoreFunctionsPlugin.percentRank(nums(vs), x, sig, false);
    });
  }

  percentrankexc(ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata('PERCENTRANK.EXC'), (r: SimpleRangeValue, x: number, sig: number) => {
      const vs = flat(r);
      const err = firstError(vs);
      return err ?? MoreFunctionsPlugin.percentRank(nums(vs), x, sig, true);
    });
  }

  prob(ast: Val, state: Val): Val {
    return this.runFunction(
      ast.args,
      state,
      this.metadata('PROB'),
      (xr: SimpleRangeValue, pr: SimpleRangeValue, lower: number, upper: number | undefined) => {
        const xs = flat(xr);
        const ps = flat(pr);
        const err = firstError(xs) ?? firstError(ps);
        if (err) return err;
        if (xs.length !== ps.length) return na('The ranges must be the same size.');
        if (nums(ps).some((p) => p < 0 || p > 1)) return numErr('Probabilities must be between 0 and 1.');
        if (Math.abs(sum(nums(ps)) - 1) > 1e-9) return numErr('Probabilities must add up to 1.');
        const hi = upper ?? lower;
        if (hi < lower) return numErr('The upper limit is below the lower limit.');
        let total = 0;
        xs.forEach((x, i) => {
          if (typeof x === 'number' && typeof ps[i] === 'number' && x >= lower && x <= hi) total += ps[i];
        });
        return total;
      },
    );
  }

  binomdistrange(ast: Val, state: Val): Val {
    return this.runFunction(
      ast.args,
      state,
      this.metadata('BINOM.DIST.RANGE'),
      (trials: number, p: number, s: number, s2: number | undefined) => {
        const n = Math.trunc(trials);
        const a = Math.trunc(s);
        const b = s2 === undefined ? a : Math.trunc(s2);
        if (n < 0 || p < 0 || p > 1 || a < 0 || a > n || b < a || b > n) return numErr();
        if (p === 0) return a === 0 ? 1 : 0;
        if (p === 1) return b === n ? 1 : 0;
        // Each term comes from logarithms, so it stays finite for large n;
        // terms far from the mean are zero in double precision.
        const reach = 40 * Math.sqrt(n * p * (1 - p)) + 800;
        const from = Math.max(a, Math.floor(n * p - reach));
        const to = Math.min(b, Math.ceil(n * p + reach));
        if (to - from > 1e7) return numErr('Too many trials.');
        const base = lnFact(n);
        const lp = Math.log(p);
        const lq = Math.log1p(-p);
        let total = 0;
        for (let k = from; k <= to; k++) total += Math.exp(base - lnFact(k) - lnFact(n - k) + k * lp + (n - k) * lq);
        return Math.min(total, 1);
      },
    );
  }

  private regressionTable(fitted: Fit, k: number, stats: boolean, transform: (x: number) => number): Val[][] {
    // Coefficients right to left (last x first), intercept last.
    const coefRow = [...fitted.coef.slice(1).reverse(), fitted.coef[0]].map(transform);
    if (!stats) return [coefRow];
    const width = k + 1;
    const padRow = (row: Val[]): Val[] => [...row, ...new Array(width - row.length).fill(na())];
    return [
      coefRow,
      [...fitted.se.slice(1).reverse(), fitted.se[0]],
      padRow([fitted.r2, fitted.sey]),
      padRow([fitted.f, fitted.df]),
      padRow([fitted.ssreg, fitted.ssresid]),
    ];
  }

  private linestOrLogest(name: string, log: boolean, ast: Val, state: Val): Val {
    return this.runFunction(
      ast.args,
      state,
      this.metadata(name),
      (yr: SimpleRangeValue, xr: SimpleRangeValue | undefined, withConst: boolean, stats: boolean) => {
        const y = yValues(yr, log);
        if (y instanceof CellError) return y;
        const xs = design(y.ys, y.shape, xr);
        if (xs instanceof CellError) return xs;
        const fitted = fit(y.ys, xs, withConst);
        if (fitted instanceof CellError) return fitted;
        return toArray(this.regressionTable(fitted, xs[0].length, stats, log ? Math.exp : (x) => x));
      },
    );
  }

  linest(ast: Val, state: Val): Val {
    return this.linestOrLogest('LINEST', false, ast, state);
  }

  logest(ast: Val, state: Val): Val {
    return this.linestOrLogest('LOGEST', true, ast, state);
  }

  private trendOrGrowth(name: string, log: boolean, ast: Val, state: Val): Val {
    return this.runFunction(
      ast.args,
      state,
      this.metadata(name),
      (yr: SimpleRangeValue, xr: SimpleRangeValue | undefined, newX: SimpleRangeValue | undefined, withConst: boolean) => {
        const y = yValues(yr, log);
        if (y instanceof CellError) return y;
        const xs = design(y.ys, y.shape, xr);
        if (xs instanceof CellError) return xs;
        const fitted = fit(y.ys, xs, withConst);
        if (fitted instanceof CellError) return fitted;
        const k = xs[0].length;
        let points: number[][];
        let shape: [number, number];
        if (newX === undefined) {
          points = xs;
          shape = y.shape;
        } else {
          const g = grid(newX);
          const err = firstError(g.flat());
          if (err) return err;
          if (g.flat().some((v) => typeof v !== 'number')) return valErr('new_x must hold numbers only.');
          if (k === 1) {
            points = (g.flat() as number[]).map((v) => [v]);
            shape = [g.length, g[0]?.length ?? 0];
          } else if (g[0]?.length === k) {
            points = g as number[][];
            shape = [g.length, 1];
          } else if (g.length === k) {
            points = Array.from({ length: g[0].length }, (_, i) => g.map((row) => row[i]) as number[]);
            shape = [1, g[0].length];
          } else return refErr('new_x does not fit known_x.');
        }
        const values = points.map((p) => {
          const v = p.reduce((acc, x, j) => acc + x * fitted.coef[j + 1], fitted.coef[0]);
          return log ? Math.exp(v) : v;
        });
        const [rows, cols] = shape;
        return toArray(Array.from({ length: rows }, (_, r) => values.slice(r * cols, (r + 1) * cols)));
      },
    );
  }

  trend(ast: Val, state: Val): Val {
    return this.trendOrGrowth('TREND', false, ast, state);
  }

  growth(ast: Val, state: Val): Val {
    return this.trendOrGrowth('GROWTH', true, ast, state);
  }

  // --- financial --------------------------------------------------------------------

  vdb(ast: Val, state: Val): Val {
    return this.runFunction(
      ast.args,
      state,
      this.metadata('VDB'),
      (cost: number, salvage: number, life: number, start: number, end: number, factor: number, noSwitch: boolean) => {
        if (cost < 0 || salvage < 0 || life <= 0 || start < 0 || end < start || end > life || factor <= 0) return numErr();
        // Depreciation of each whole period, with the switch to straight-line
        // once that is larger (unless no_switch); fractions of a period take
        // their share of it.
        let book = cost;
        let total = 0;
        let straight = false;
        const periods = Math.ceil(end);
        for (let p = 0; p < periods && p < Math.ceil(life); p++) {
          const remaining = life - p;
          const ddb = Math.min((book * factor) / life, Math.max(0, book - salvage));
          const sl = remaining > 0 ? (book - salvage) / remaining : 0;
          if (!noSwitch && !straight && sl > ddb) straight = true;
          const dep = Math.max(0, straight ? sl : ddb);
          const from = Math.max(start, p);
          const to = Math.min(end, p + 1);
          if (to > from) total += dep * (to - from);
          book -= dep;
        }
        return total;
      },
    );
  }

  // AMORLINC / AMORDEGRC: the French accounting depreciation of one period
  // (basis as in YEARFRAC).
  private yearFrac(start: number, end: number, basis: number): number {
    const days = end - start;
    switch (basis) {
      case 0: {
        const d1 = this.dateTimeHelper.numberToSimpleDate(start);
        const d2 = this.dateTimeHelper.numberToSimpleDate(end);
        const dd1 = Math.min(d1.day, 30);
        const dd2 = d2.day === 31 && dd1 >= 30 ? 30 : d2.day;
        return ((d2.year - d1.year) * 360 + (d2.month - d1.month) * 30 + (dd2 - dd1)) / 360;
      }
      case 1: {
        // Actual days over the actual length of the year, as Excel counts
        // it: within a year 366 if a 29 February is covered (or the year is
        // a leap year), over several years their average length.
        const d1 = this.dateTimeHelper.numberToSimpleDate(start);
        const d2 = this.dateTimeHelper.numberToSimpleDate(end);
        const leap = (y: number): boolean => (y % 4 === 0 && y % 100 !== 0) || y % 400 === 0;
        if (d1.year === d2.year) return days / (leap(d1.year) ? 366 : 365);
        const withinYear =
          d2.year === d1.year + 1 && (d2.month < d1.month || (d2.month === d1.month && d2.day <= d1.day));
        if (withinYear) {
          const feb29 = (leap(d1.year) && d1.month <= 2) || (leap(d2.year) && (d2.month > 2 || (d2.month === 2 && d2.day === 29)));
          return days / (feb29 ? 366 : 365);
        }
        let total = 0;
        for (let y = d1.year; y <= d2.year; y++) total += leap(y) ? 366 : 365;
        return days / (total / (d2.year - d1.year + 1));
      }
      case 3:
        return days / 365;
      default:
        return days / 360;
    }
  }

  amorlinc(ast: Val, state: Val): Val {
    return this.runFunction(
      ast.args,
      state,
      this.metadata('AMORLINC'),
      (cost: number, purchased: number, firstPeriod: number, salvage: number, period: number, rate: number, basis: number) => {
        if (cost < 0 || salvage < 0 || salvage > cost || rate <= 0 || period < 0 || basis === 2 || basis < 0 || basis > 4) return numErr();
        const per = Math.trunc(period);
        const full = cost * rate;
        const first = this.yearFrac(purchased, firstPeriod, basis) * full;
        const depreciable = cost - salvage;
        const fullPeriods = Math.floor((depreciable - first) / full);
        if (per === 0) return Math.min(first, depreciable);
        if (per <= fullPeriods) return full;
        if (per === fullPeriods + 1) return Math.max(0, depreciable - first - fullPeriods * full);
        return 0;
      },
    );
  }

  amordegrc(ast: Val, state: Val): Val {
    return this.runFunction(
      ast.args,
      state,
      this.metadata('AMORDEGRC'),
      (cost: number, purchased: number, firstPeriod: number, salvage: number, period: number, rate: number, basis: number) => {
        if (cost < 0 || salvage < 0 || rate <= 0 || period < 0 || basis === 2 || basis < 0 || basis > 4) return numErr();
        const life = 1 / rate;
        if (life >= 3 && life < 4) return numErr('The asset life must not be between 3 and 4 years.');
        const coeff = life < 3 ? 1 : life < 5 ? 1.5 : life <= 6 ? 2 : 2.5;
        const r = rate * coeff;
        const per = Math.trunc(period);
        let dep = Math.round(this.yearFrac(purchased, firstPeriod, basis) * r * cost);
        let book = cost - dep;
        if (per === 0) return dep;
        for (let n = 1; n <= per; n++) {
          const left = Math.ceil(life) - n;
          if (left === 1) dep = Math.round(book * 0.5);
          else if (left === 0) dep = Math.round(book * 0.5) === 0 ? 0 : book;
          else if (left < 0) dep = 0;
          else dep = Math.round(r * book);
          if (book - dep < salvage) dep = Math.max(0, book - salvage);
          book -= dep;
        }
        return dep;
      },
    );
  }

  euroconvert(ast: Val, state: Val): Val {
    return this.runFunction(
      ast.args,
      state,
      this.metadata('EUROCONVERT'),
      (n: number, source: string, target: string, fullPrecision: boolean, triangulation: number | undefined) => {
        const from = EURO[source.toUpperCase()];
        const to = EURO[target.toUpperCase()];
        if (!from || !to) return valErr('Unknown currency.');
        if (triangulation !== undefined && Math.trunc(triangulation) < 3) return valErr('triangulation_precision must be at least 3.');
        let euros = n / from[0];
        if (triangulation !== undefined && source.toUpperCase() !== 'EUR' && target.toUpperCase() !== 'EUR') {
          const f = 10 ** Math.trunc(triangulation);
          euros = Math.round(euros * f) / f;
        }
        const out = euros * to[0];
        if (fullPrecision) return out;
        const f = 10 ** to[1];
        return Math.round(out * f) / f;
      },
    );
  }

  // --- engineering --------------------------------------------------------------------

  convert(ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata('CONVERT'), (n: number, fromUnit: string, toUnit: string) => {
      const a = unitOf(fromUnit);
      const b = unitOf(toUnit);
      if (!a || !b || a.cat !== b.cat) return na('The units do not convert into each other.');
      if (a.cat === 'temperature') return fromKelvin(toKelvin(n, fromUnit), toUnit);
      return (n * a.factor) / b.factor;
    });
  }

  // --- arrays -----------------------------------------------------------------------

  private wrap(name: string, byRow: boolean, ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata(name), (v: Val, count: number, padWith: Val) => {
      const g = v instanceof SimpleRangeValue ? grid(v) : [[raw(v)]];
      if (g.length !== 1 && g[0].length !== 1) return valErr('The vector must be one row or one column.');
      const items = g.flat();
      const w = Math.trunc(count);
      if (w < 1) return numErr('wrap_count must be at least 1.');
      const large = tooLarge(Math.ceil(items.length / w), w);
      if (large) return large;
      const filler = padWith === undefined ? na() : raw(padWith);
      const chunks: Val[][] = [];
      for (let i = 0; i < items.length; i += w) {
        const chunk = items.slice(i, i + w);
        while (chunk.length < w) chunk.push(filler);
        chunks.push(chunk);
      }
      if (byRow) return toArray(chunks);
      return toArray(Array.from({ length: w }, (_, r) => chunks.map((c) => c[r])));
    });
  }

  wraprows(ast: Val, state: Val): Val {
    return this.wrap('WRAPROWS', true, ast, state);
  }

  wrapcols(ast: Val, state: Val): Val {
    return this.wrap('WRAPCOLS', false, ast, state);
  }

  randarray(ast: Val, state: Val): Val {
    return this.runFunction(
      ast.args,
      state,
      this.metadata('RANDARRAY'),
      (rows: number, cols: number, lo: number, hi: number, whole: boolean) => {
        const r = Math.trunc(rows);
        const c = Math.trunc(cols);
        if (r < 1 || c < 1) return valErr('rows and columns must be at least 1.');
        const large = tooLarge(r, c);
        if (large) return large;
        if (hi < lo) return valErr('max must not be less than min.');
        if (whole && Math.ceil(lo) > Math.floor(hi)) return valErr('No whole number between min and max.');
        const next = (): number =>
          whole ? Math.ceil(lo) + Math.floor(Math.random() * (Math.floor(hi) - Math.ceil(lo) + 1)) : lo + Math.random() * (hi - lo);
        return toArray(Array.from({ length: r }, () => Array.from({ length: c }, next)));
      },
    );
  }

  trimrange(ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata('TRIMRANGE'), (r: SimpleRangeValue, trimRows: number, trimCols: number) => {
      const g = grid(r);
      const tr = Math.trunc(trimRows);
      const tc = Math.trunc(trimCols);
      if (tr < 0 || tr > 3 || tc < 0 || tc > 3) return valErr('trim_rows and trim_cols must be 0 to 3.');
      const emptyRow = (i: number): boolean => g[i].every(isBlank);
      const emptyCol = (j: number): boolean => g.every((row) => isBlank(row[j]));
      let r0 = 0;
      let r1 = g.length - 1;
      let c0 = 0;
      let c1 = (g[0]?.length ?? 0) - 1;
      if (tr === 1 || tr === 3) while (r0 <= r1 && emptyRow(r0)) r0++;
      if (tr === 2 || tr === 3) while (r1 >= r0 && emptyRow(r1)) r1--;
      if (tc === 1 || tc === 3) while (c0 <= c1 && emptyCol(c0)) c0++;
      if (tc === 2 || tc === 3) while (c1 >= c0 && emptyCol(c1)) c1--;
      if (r0 > r1 || c0 > c1) return refErr('The range is empty.');
      return toArray(g.slice(r0, r1 + 1).map((row) => row.slice(c0, c1 + 1).map((v) => (isBlank(v) ? 0 : v))));
    });
  }

  // --- references ---------------------------------------------------------------------

  // INDIRECT reads the cell or range a text names. It is volatile: the
  // formula does not know which cells it reads before it runs, so it is
  // computed again after every change.
  indirect(ast: Val, state: Val): Val {
    return this.runFunction(ast.args, state, this.metadata('INDIRECT'), (text: string, a1: boolean) => {
      const here = state.formulaAddress;
      const ref = parseRef(text, a1, { row: here.row, col: here.col });
      if (ref === null) return refErr();
      let sheet = here.sheet;
      if (ref.sheet !== undefined) {
        const id = this.dependencyGraph.sheetMapping.getSheetId(ref.sheet);
        if (id === undefined) return refErr('No such sheet.');
        sheet = id;
      }
      const cells = (ref.r1 - ref.r0 + 1) * (ref.c1 - ref.c0 + 1);
      if (cells > MAX_ARRAY_CELLS) return refErr('The range is too large.');
      const read = (row: number, col: number): Val => {
        const v = this.dependencyGraph.getScalarValue({ sheet, row, col });
        return v instanceof CellError ? v : raw(v);
      };
      if (cells === 1) return read(ref.r0, ref.c0);
      return SimpleRangeValue.onlyValues(
        Array.from({ length: ref.r1 - ref.r0 + 1 }, (_, i) =>
          Array.from({ length: ref.c1 - ref.c0 + 1 }, (_, j) => read(ref.r0 + i, ref.c0 + j)),
        ),
      );
    });
  }

  // AREAS counts the areas of a reference; the grammar has no multi-area
  // references, so a cell or range is one.
  areas(ast: Val, state: Val): Val {
    const arg = ast.args[0];
    if (arg === undefined) return valErr();
    if (arg.type === 'CELL_REFERENCE' || arg.type === 'CELL_RANGE' || arg.type === 'COLUMN_RANGE' || arg.type === 'ROW_RANGE') {
      return 1;
    }
    const v = this.evaluateAst(arg, state);
    return v instanceof CellError ? v : valErr('AREAS needs a reference.');
  }

  // --- size hints for array results (upper bounds, see excelFunctions.ts) -------

  private sizes(ast: Val, state: Val): ArraySize[] {
    return ast.args.map((a: Val) => this.arraySizeForAst(a, state));
  }

  firstArgSize(ast: Val, state: Val): ArraySize {
    const s = this.sizes(ast, state)[0];
    return s ?? ArraySize.error();
  }

  regressionSize(ast: Val, state: Val): ArraySize {
    const s = this.sizes(ast, state);
    if (s.length === 0) return ArraySize.error();
    const y = s[0];
    const x = s[1];
    // x columns: as many as known_x has across the direction y does not run.
    let k = 1;
    if (x !== undefined && ast.args[1]?.type !== 'EMPTY') k = y.width === 1 ? x.width : y.height === 1 ? x.height : 1;
    return new ArraySize(k + 1, 5);
  }

  trendSize(ast: Val, state: Val): ArraySize {
    const s = this.sizes(ast, state);
    const target = s[2] !== undefined && ast.args[2]?.type !== 'EMPTY' ? s[2] : s[0];
    return target ?? ArraySize.error();
  }

  // resultSize is for functions whose result is as large as their arguments'
  // values say (TEXTSPLIT(A1,","), MUNIT(B1), INDIRECT(C1)): it computes the
  // result and measures it. When the values are not there yet, because the
  // sheet is still loading, that is one cell; FormulaEngine enters these
  // formulas (DYNAMIC_SIZE_FORMULA) again once they are.
  resultSize(ast: Val, state: Val): ArraySize {
    try {
      const v = this.evaluateAst(ast, state);
      return v instanceof SimpleRangeValue ? new ArraySize(v.width(), v.height()) : ArraySize.scalar();
    } catch {
      return ArraySize.scalar();
    }
  }
}

const optional = { optionalArg: true } as const;
const anyArg = { argumentType: T.ANY } as const;
const rangeArg = { argumentType: T.RANGE } as const;
const num = { argumentType: T.NUMBER } as const;
const optRange = { argumentType: T.RANGE, ...optional } as const;
const arrayResult = { vectorizationForbidden: true } as const;

MoreFunctionsPlugin.implementedFunctions = {
  REGEXTEST: {
    method: 'regextest',
    parameters: [{ argumentType: T.STRING }, { argumentType: T.STRING }, { argumentType: T.NUMBER, defaultValue: 0 }],
  },
  REGEXEXTRACT: {
    method: 'regexextract',
    parameters: [
      { argumentType: T.STRING },
      { argumentType: T.STRING },
      { argumentType: T.NUMBER, defaultValue: 0 },
      { argumentType: T.NUMBER, defaultValue: 0 },
    ],
    sizeOfResultArrayMethod: 'resultSize',
  },
  REGEXREPLACE: {
    method: 'regexreplace',
    parameters: [
      { argumentType: T.STRING },
      { argumentType: T.STRING },
      { argumentType: T.STRING },
      { argumentType: T.NUMBER, defaultValue: 0 },
      { argumentType: T.NUMBER, defaultValue: 0 },
    ],
  },
  TEXTSPLIT: {
    method: 'textsplit',
    parameters: [
      { argumentType: T.STRING },
      { argumentType: T.ANY, ...optional },
      { argumentType: T.ANY, ...optional },
      { argumentType: T.BOOLEAN, defaultValue: false },
      { argumentType: T.NUMBER, defaultValue: 0 },
      { argumentType: T.SCALAR, ...optional },
    ],
    sizeOfResultArrayMethod: 'resultSize',
    ...arrayResult,
  },
  VALUETOTEXT: { method: 'valuetotext', parameters: [{ argumentType: T.SCALAR }, { argumentType: T.NUMBER, defaultValue: 0 }] },
  ARRAYTOTEXT: { method: 'arraytotext', parameters: [anyArg, { argumentType: T.NUMBER, defaultValue: 0 }], ...arrayResult },
  ENCODEURL: { method: 'encodeurl', parameters: [{ argumentType: T.STRING }] },
  ASC: { method: 'asc', parameters: [{ argumentType: T.STRING }] },
  DBCS: { method: 'dbcs', parameters: [{ argumentType: T.STRING }] },
  BAHTTEXT: { method: 'bahttext', parameters: [num] },
  LENB: { method: 'lenb', parameters: [{ argumentType: T.STRING }] },
  LEFTB: { method: 'leftb', parameters: [{ argumentType: T.STRING }, { argumentType: T.NUMBER, defaultValue: 1 }] },
  RIGHTB: { method: 'rightb', parameters: [{ argumentType: T.STRING }, { argumentType: T.NUMBER, defaultValue: 1 }] },
  MIDB: { method: 'midb', parameters: [{ argumentType: T.STRING }, num, num] },
  FINDB: {
    method: 'findb',
    parameters: [{ argumentType: T.STRING }, { argumentType: T.STRING }, { argumentType: T.NUMBER, defaultValue: 1 }],
  },
  SEARCHB: {
    method: 'searchb',
    parameters: [{ argumentType: T.STRING }, { argumentType: T.STRING }, { argumentType: T.NUMBER, defaultValue: 1 }],
  },
  REPLACEB: {
    method: 'replaceb',
    parameters: [{ argumentType: T.STRING }, num, num, { argumentType: T.STRING }],
  },
  'ERF.PRECISE': { method: 'erfprecise', parameters: [num] },
  'ERFC.PRECISE': { method: 'erfcprecise', parameters: [num] },
  MDETERM: { method: 'mdeterm', parameters: [rangeArg], ...arrayResult },
  MINVERSE: { method: 'minverse', parameters: [rangeArg], sizeOfResultArrayMethod: 'firstArgSize', ...arrayResult },
  MUNIT: { method: 'munit', parameters: [num], sizeOfResultArrayMethod: 'resultSize', ...arrayResult },
  PERCENTOF: { method: 'percentof', parameters: [anyArg, anyArg], ...arrayResult },
  GESTEP: { method: 'gestep', parameters: [num, { argumentType: T.NUMBER, defaultValue: 0 }] },
  AGGREGATE: {
    method: 'aggregate',
    parameters: [num, num, anyArg],
    repeatLastArgs: 1,
    ...arrayResult,
  },
  KURT: { method: 'kurt', parameters: [anyArg], repeatLastArgs: 1 },
  'PERCENTRANK.INC': { method: 'percentrankinc', parameters: [rangeArg, num, { argumentType: T.NUMBER, defaultValue: 3 }] },
  'PERCENTRANK.EXC': { method: 'percentrankexc', parameters: [rangeArg, num, { argumentType: T.NUMBER, defaultValue: 3 }] },
  PROB: { method: 'prob', parameters: [rangeArg, rangeArg, num, { argumentType: T.NUMBER, ...optional }] },
  'BINOM.DIST.RANGE': { method: 'binomdistrange', parameters: [num, num, num, { argumentType: T.NUMBER, ...optional }] },
  LINEST: {
    method: 'linest',
    parameters: [rangeArg, optRange, { argumentType: T.BOOLEAN, defaultValue: true }, { argumentType: T.BOOLEAN, defaultValue: false }],
    sizeOfResultArrayMethod: 'regressionSize',
    ...arrayResult,
  },
  LOGEST: {
    method: 'logest',
    parameters: [rangeArg, optRange, { argumentType: T.BOOLEAN, defaultValue: true }, { argumentType: T.BOOLEAN, defaultValue: false }],
    sizeOfResultArrayMethod: 'regressionSize',
    ...arrayResult,
  },
  TREND: {
    method: 'trend',
    parameters: [rangeArg, optRange, optRange, { argumentType: T.BOOLEAN, defaultValue: true }],
    sizeOfResultArrayMethod: 'trendSize',
    ...arrayResult,
  },
  GROWTH: {
    method: 'growth',
    parameters: [rangeArg, optRange, optRange, { argumentType: T.BOOLEAN, defaultValue: true }],
    sizeOfResultArrayMethod: 'trendSize',
    ...arrayResult,
  },
  VDB: {
    method: 'vdb',
    parameters: [num, num, num, num, num, { argumentType: T.NUMBER, defaultValue: 2 }, { argumentType: T.BOOLEAN, defaultValue: false }],
  },
  AMORLINC: {
    method: 'amorlinc',
    parameters: [num, num, num, num, num, num, { argumentType: T.NUMBER, defaultValue: 0 }],
  },
  AMORDEGRC: {
    method: 'amordegrc',
    parameters: [num, num, num, num, num, num, { argumentType: T.NUMBER, defaultValue: 0 }],
  },
  EUROCONVERT: {
    method: 'euroconvert',
    parameters: [
      num,
      { argumentType: T.STRING },
      { argumentType: T.STRING },
      { argumentType: T.BOOLEAN, defaultValue: false },
      { argumentType: T.NUMBER, ...optional },
    ],
  },
  CONVERT: { method: 'convert', parameters: [num, { argumentType: T.STRING }, { argumentType: T.STRING }] },
  WRAPROWS: {
    method: 'wraprows',
    parameters: [anyArg, num, { argumentType: T.SCALAR, ...optional }],
    sizeOfResultArrayMethod: 'resultSize',
    ...arrayResult,
  },
  WRAPCOLS: {
    method: 'wrapcols',
    parameters: [anyArg, num, { argumentType: T.SCALAR, ...optional }],
    sizeOfResultArrayMethod: 'resultSize',
    ...arrayResult,
  },
  RANDARRAY: {
    method: 'randarray',
    parameters: [
      { argumentType: T.NUMBER, defaultValue: 1 },
      { argumentType: T.NUMBER, defaultValue: 1 },
      { argumentType: T.NUMBER, defaultValue: 0 },
      { argumentType: T.NUMBER, defaultValue: 1 },
      { argumentType: T.BOOLEAN, defaultValue: false },
    ],
    sizeOfResultArrayMethod: 'resultSize',
    isVolatile: true,
    ...arrayResult,
  },
  TRIMRANGE: {
    method: 'trimrange',
    parameters: [rangeArg, { argumentType: T.NUMBER, defaultValue: 3 }, { argumentType: T.NUMBER, defaultValue: 3 }],
    sizeOfResultArrayMethod: 'firstArgSize',
    ...arrayResult,
  },
  INDIRECT: {
    method: 'indirect',
    parameters: [{ argumentType: T.STRING }, { argumentType: T.BOOLEAN, defaultValue: true }],
    sizeOfResultArrayMethod: 'resultSize',
    isVolatile: true,
    ...arrayResult,
  },
  AREAS: { method: 'areas', parameters: [anyArg], doesNotNeedArgumentsToBeComputed: true },
};

MoreFunctionsPlugin.aliases = {
  PERCENTRANK: 'PERCENTRANK.INC',
  JIS: 'DBCS',
};

export const moreFunctionNames = [
  ...Object.keys(MoreFunctionsPlugin.implementedFunctions),
  ...Object.keys(MoreFunctionsPlugin.aliases ?? {}),
];

// DYNAMIC_SIZE_FORMULA matches formulas whose spill size depends on values.
export const DYNAMIC_SIZE_FORMULA = new RegExp(
  `^\\s*=.*\\b(${Object.entries(MoreFunctionsPlugin.implementedFunctions)
    .filter(([, f]) => f.sizeOfResultArrayMethod === 'resultSize')
    .map(([name]) => name)
    .join('|')})\\s*\\(`,
  'is',
);
