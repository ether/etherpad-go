import { describe, it, expect, beforeAll } from 'vitest';
import { FormulaEngine } from './formulaEngine';
import { moreFunctionNames } from './moreFunctions';

// Fixture in A:C; formulas go into column Z, spilled results are read back.
let e: FormulaEngine;

const FIXTURE = [
  // A    B    C
  ['1', '2', 'x'],
  ['2', '4', ''],
  ['3', '6', 'y'],
  ['4', '8', ''],
];

const evalAt = (formula: string, row = 0, col = 25): string => e.setCell(row, col, formula).value;
const num = (formula: string): number => Number(evalAt(formula));
const spill = (formula: string, row: number, col: number): string => {
  e.setCell(20, 20, formula);
  return e.getValue(row, col).value;
};

beforeAll(() => {
  e = new FormulaEngine();
  FIXTURE.forEach((cells, r) => cells.forEach((raw, c) => e.setCell(r, c, raw)));
});

describe('registration', () => {
  it('exposes the functions to autocomplete', () => {
    const names = new FormulaEngine().functionNames();
    for (const n of moreFunctionNames) expect(names).toContain(n);
  });
});

describe('text', () => {
  it('REGEXTEST / REGEXEXTRACT / REGEXREPLACE', () => {
    expect(evalAt('=REGEXTEST("abc123","[0-9]+")')).toBe('true');
    expect(evalAt('=REGEXTEST("ABC","abc",1)')).toBe('true');
    expect(evalAt('=REGEXEXTRACT("tel 0681-123","[0-9]+")')).toBe('0681');
    expect(spill('=REGEXEXTRACT("a1b22c333","[0-9]+",1)', 22, 20)).toBe('333');
    expect(spill('=REGEXEXTRACT("max@ex.de","(\\w+)@(\\w+)",2)', 20, 21)).toBe('ex');
    expect(evalAt('=REGEXREPLACE("a1b2","[0-9]","#")')).toBe('a#b#');
    expect(evalAt('=REGEXREPLACE("a1b2","[0-9]","#",2)')).toBe('a1b#');
    expect(evalAt('=REGEXEXTRACT("abc","[0-9]")')).toBe('#N/A');
  });

  it('TEXTSPLIT splits into columns and rows', () => {
    expect(spill('=TEXTSPLIT("a,b;c,d",",",";")', 21, 21)).toBe('d');
    expect(spill('=TEXTSPLIT("a,b;c",",",";")', 21, 21)).toBe('#N/A');
    expect(spill('=TEXTSPLIT("a,,b",",",,TRUE())', 20, 21)).toBe('b');
  });

  it('ARRAYTOTEXT / VALUETOTEXT', () => {
    expect(evalAt('=ARRAYTOTEXT(A1:B2)')).toBe('1, 2, 2, 4');
    expect(evalAt('=ARRAYTOTEXT(A1:B2,1)')).toBe('{1,2;2,4}');
    expect(evalAt('=VALUETOTEXT("hi",1)')).toBe('"hi"');
  });

  it('ENCODEURL, ASC, DBCS, BAHTTEXT, byte variants', () => {
    expect(evalAt('=ENCODEURL("a b&c")')).toBe('a%20b%26c');
    expect(evalAt('=ASC("ＡＢＣ")')).toBe('ABC');
    expect(evalAt('=DBCS("AB")')).toBe('ＡＢ');
    expect(evalAt('=JIS("A")')).toBe('Ａ');
    expect(evalAt('=BAHTTEXT(1234)')).toBe('หนึ่งพันสองร้อยสามสิบสี่บาทถ้วน');
    expect(evalAt('=BAHTTEXT(21.5)')).toBe('ยี่สิบเอ็ดบาทห้าสิบสตางค์');
    expect(num('=LENB("abc")')).toBe(3);
    expect(evalAt('=MIDB("abcdef",2,3)')).toBe('bcd');
    expect(num('=SEARCHB("c*","abcd")')).toBe(3);
    expect(evalAt('=REPLACEB("abcdef",2,3,"X")')).toBe('aXef');
  });
});

describe('math', () => {
  it('MDETERM / MINVERSE / MUNIT', () => {
    expect(num('=MDETERM(A1:B2)')).toBeCloseTo(0);
    expect(num('=MDETERM({1,2;3,4})')).toBeCloseTo(-2);
    expect(Number(spill('=MINVERSE({1,2;3,4})', 21, 20))).toBeCloseTo(1.5);
    expect(evalAt('=MINVERSE(A1:B2)')).toBe('#NUM!');
    expect(spill('=MUNIT(3)', 22, 22)).toBe('1');
    expect(spill('=MUNIT(3)', 22, 21)).toBe('0');
  });

  it('AGGREGATE ignores errors with option 6', () => {
    expect(num('=AGGREGATE(9,6,A1:A4)')).toBe(10);
    expect(num('=AGGREGATE(9,6,{1,2,#DIV/0!,4})')).toBe(7);
    expect(evalAt('=AGGREGATE(9,0,{1,#DIV/0!})')).toBe('#DIV/0!');
    expect(num('=AGGREGATE(14,6,A1:A4,2)')).toBe(3);
    expect(num('=AGGREGATE(12,6,A1:A4)')).toBe(2.5);
    expect(num('=AGGREGATE(16,6,A1:A4,0.5)')).toBe(2.5);
  });

  it('PERCENTOF, GESTEP, ERF.PRECISE', () => {
    expect(num('=PERCENTOF(A1:A2,A1:A4)')).toBeCloseTo(0.3);
    expect(num('=GESTEP(5,4)')).toBe(1);
    expect(num('=GESTEP(-1)')).toBe(0);
    expect(num('=ERF.PRECISE(1)')).toBeCloseTo(0.8427007929, 9);
    expect(num('=ERFC.PRECISE(3)')).toBeCloseTo(2.209049699858544e-5, 15);
  });
});

describe('statistics', () => {
  it('KURT', () => {
    expect(num('=KURT(3,4,5,2,3,4,5,6,4,7)')).toBeCloseTo(-0.151799637, 8);
  });

  it('PERCENTRANK family', () => {
    expect(num('=PERCENTRANK.INC({1,2,3,4,5,6,7,8,9,10},4)')).toBeCloseTo(0.333);
    expect(num('=PERCENTRANK({1,2,3,4,5,6,7,8,9,10},4)')).toBeCloseTo(0.333);
    expect(num('=PERCENTRANK.EXC({1,2,3,4,5,6,7,8,9,10},7)')).toBeCloseTo(0.636);
    expect(num('=PERCENTRANK.INC({1,2,3,4},2.5)')).toBeCloseTo(0.5);
  });

  it('PROB and BINOM.DIST.RANGE', () => {
    expect(num('=PROB({0,1,2,3},{0.2,0.3,0.1,0.4},2)')).toBeCloseTo(0.1);
    expect(num('=PROB({0,1,2,3},{0.2,0.3,0.1,0.4},1,3)')).toBeCloseTo(0.8);
    expect(num('=BINOM.DIST.RANGE(60,0.75,48)')).toBeCloseTo(0.083974967, 8);
    expect(num('=BINOM.DIST.RANGE(60,0.75,45,50)')).toBeCloseTo(0.523629793, 8);
  });

  it('LINEST / TREND / GROWTH / LOGEST', () => {
    // y = 2x: slope 2, intercept 0.
    expect(Number(spill('=LINEST(B1:B4,A1:A4)', 20, 20))).toBeCloseTo(2);
    expect(Number(spill('=LINEST(B1:B4,A1:A4)', 20, 21))).toBeCloseTo(0);
    expect(Number(spill('=LINEST(B1:B4,A1:A4,TRUE(),TRUE())', 22, 20))).toBeCloseTo(1);
    expect(Number(spill('=TREND(B1:B4,A1:A4,{5;6})', 21, 20))).toBeCloseTo(12);
    expect(Number(spill('=GROWTH({2;4;8;16},{1;2;3;4},{5})', 20, 20))).toBeCloseTo(32);
    expect(Number(spill('=LOGEST({2;4;8;16},{1;2;3;4})', 20, 20))).toBeCloseTo(2);
    // Two x columns: y = 1 + 2*x1 + 3*x2.
    expect(Number(spill('=LINEST({6;8;12;14;19},{1,1;2,1;1,3;2,3;3,4})', 20, 20))).toBeCloseTo(3);
    expect(Number(spill('=LINEST({6;8;12;14;19},{1,1;2,1;1,3;2,3;3,4})', 20, 21))).toBeCloseTo(2);
    expect(Number(spill('=LINEST({6;8;12;14;19},{1,1;2,1;1,3;2,3;3,4})', 20, 22))).toBeCloseTo(1);
  });
});

describe('financial', () => {
  it('VDB', () => {
    expect(num('=VDB(2400,300,10*365,0,1)')).toBeCloseTo(1.315068493, 6);
    expect(num('=VDB(2400,300,10,0,1)')).toBeCloseTo(480);
    expect(num('=VDB(2400,300,10*12,6,18)')).toBeCloseTo(396.3060533, 4);
    expect(num('=VDB(2400,300,10,0,0.875,1.5)')).toBeCloseTo(315);
  });

  it('AMORLINC / AMORDEGRC (Microsoft examples)', () => {
    expect(num('=AMORLINC(2400,DATE(2008,8,19),DATE(2008,12,31),300,1,0.15,1)')).toBeCloseTo(360, 0);
    expect(num('=AMORDEGRC(2400,DATE(2008,8,19),DATE(2008,12,31),300,1,0.15,1)')).toBe(776);
  });

  it('EUROCONVERT', () => {
    expect(num('=EUROCONVERT(1,"EUR","DEM")')).toBe(1.96);
    expect(num('=EUROCONVERT(1.95583,"DEM","EUR")')).toBe(1);
    expect(num('=EUROCONVERT(100,"FRF","DEM",TRUE(),3)')).toBeCloseTo(29.8164, 3);
    expect(evalAt('=EUROCONVERT(1,"EUR","USD")')).toBe('#VALUE!');
  });
});

describe('engineering', () => {
  it('CONVERT', () => {
    expect(num('=CONVERT(1,"lbm","kg")')).toBeCloseTo(0.45359237);
    expect(num('=CONVERT(68,"F","C")')).toBeCloseTo(20);
    expect(num('=CONVERT(1,"km","mi")')).toBeCloseTo(0.621371192);
    expect(num('=CONVERT(1,"m2","ft2")')).toBeCloseTo(10.7639104);
    expect(num('=CONVERT(1,"kibyte","bit")')).toBe(8192);
    expect(evalAt('=CONVERT(2.5,"ft","sec")')).toBe('#N/A');
  });
});

describe('arrays', () => {
  it('WRAPROWS / WRAPCOLS pad the last chunk', () => {
    expect(spill('=WRAPROWS({1,2,3,4,5},2)', 22, 20)).toBe('5');
    expect(spill('=WRAPROWS({1,2,3,4,5},2)', 22, 21)).toBe('#N/A');
    expect(spill('=WRAPROWS({1,2,3,4,5},2,0)', 22, 21)).toBe('0');
    expect(spill('=WRAPCOLS({1,2,3,4,5},2)', 21, 21)).toBe('4');
  });

  it('RANDARRAY stays within bounds', () => {
    const v = Number(spill('=RANDARRAY(2,2,5,6,TRUE())', 21, 21));
    expect([5, 6]).toContain(v);
  });

  it('TRIMRANGE drops empty outer rows and columns', () => {
    e.setCell(10, 0, '');
    e.setCell(11, 1, 'a');
    e.setCell(12, 2, 'b');
    expect(spill('=ROWS(TRIMRANGE(A10:D14))', 20, 20)).toBe('2');
    expect(spill('=COLUMNS(TRIMRANGE(A10:D14))', 20, 20)).toBe('2');
  });
});

describe('references', () => {
  it('INDIRECT reads cells and ranges', () => {
    expect(num('=INDIRECT("B3")')).toBe(6);
    expect(num('=SUM(INDIRECT("A1:A4"))')).toBe(10);
    expect(num('=INDIRECT("R2C2",FALSE())')).toBe(4);
    expect(evalAt('=INDIRECT("nope")')).toBe('#REF!');
  });

  it('INDIRECT follows later changes', () => {
    e.setCell(15, 0, '5');
    expect(evalAt('=INDIRECT("A16")*2', 15, 25)).toBe('10');
    e.setCell(15, 0, '7');
    expect(Number(e.getValue(15, 25).value)).toBe(14);
  });

  it('AREAS', () => {
    expect(num('=AREAS(A1:B2)')).toBe(1);
  });
});

describe('limits and sizes', () => {
  it('a pattern that would backtrack for ever answers at once', () => {
    const t0 = Date.now();
    expect(evalAt('=REGEXTEST(REPT("a",5000)&"!","^(a+)+$")')).toBe('false');
    expect(evalAt('=REGEXREPLACE(REPT("a",5000)&"!","(a+)+$","x")')).toHaveLength(5001);
    expect(Date.now() - t0).toBeLessThan(2000);
    expect(evalAt('=REGEXTEST("ab","a(?=b)")')).toBe('#VALUE!'); // no lookahead
  });

  it('REGEXREPLACE fills in groups', () => {
    expect(evalAt('=REGEXREPLACE("Doe, Jane","(\\w+), (\\w+)","$2 $1")')).toBe('Jane Doe');
    expect(evalAt('=REGEXREPLACE("a1b2c3","[0-9]","#",-1)')).toBe('a1b2c#');
    expect(evalAt('=REGEXREPLACE("a1","[0-9]","#",-5)')).toBe('a1');
    expect(evalAt('=REGEXREPLACE("5","[0-9]","$$$0")')).toBe('$5');
  });

  it('refuses arrays that would fill the memory', () => {
    e.setCell(30, 0, '10000');
    for (const f of ['MUNIT(A31)', 'RANDARRAY(A31,A31)', 'WRAPROWS(A1:A4,A31*100)', 'WRAPCOLS(A1:A4,A31*100)']) {
      expect(evalAt(`=${f}`), f).toBe('#NUM!');
    }
  });

  it('BINOM.DIST.RANGE handles many trials', () => {
    const t0 = Date.now();
    expect(num('=BINOM.DIST.RANGE(100000,0.5,0,100000)')).toBeCloseTo(1, 8);
    expect(num('=BINOM.DIST.RANGE(100000,0.5,50000)')).toBeCloseTo(0.002523126, 8);
    expect(num('=BINOM.DIST.RANGE(5,0,0,3)')).toBe(1);
    expect(num('=BINOM.DIST.RANGE(5,1,0,4)')).toBe(0);
    expect(Date.now() - t0).toBeLessThan(2000);
  });

  it('PROB refuses reversed limits', () => {
    expect(evalAt('=PROB({1,2},{0.5,0.5},2,1)')).toBe('#NUM!');
  });

  it('actual/actual depreciation counts leap years', () => {
    const f = (from: string, to: string): number => num(`=AMORLINC(1000,DATE(${from}),DATE(${to}),0,0,0.5,1)`);
    expect(f('2020,3,1', '2020,7,1')).toBeCloseTo((122 / 366) * 500, 7);
    expect(f('2021,3,1', '2021,7,1')).toBeCloseTo((122 / 365) * 500, 7);
    expect(f('2019,11,1', '2020,2,1')).toBeCloseTo((92 / 365) * 500, 7);
    expect(f('2019,11,1', '2020,3,1')).toBeCloseTo((121 / 366) * 500, 7);
  });

  it('LINEST stays exact for dates and tiny values', () => {
    expect(Number(spill('=LINEST({1;3;5;7},{46000;46001;46002;46003})', 20, 20))).toBeCloseTo(2, 9);
    expect(Number(spill('=LINEST({1;2;3},{0.000000001;0.000000002;0.000000003})', 20, 20)) / 1e9).toBeCloseTo(1, 9);
    // Standard errors against the textbook formulas.
    expect(Number(spill('=LINEST({1;2;4},{1;2;3},TRUE(),TRUE())', 21, 20))).toBeCloseTo(0.288675135, 8);
    expect(Number(spill('=LINEST({1;2;4},{1;2;3},TRUE(),TRUE())', 21, 21))).toBeCloseTo(0.623609564, 8);
    expect(evalAt('=LINEST({1;2;3},{5;5;5})')).toBe('#NUM!');
  });

  it('spills as far as the values in other cells say', () => {
    e.setCell(31, 0, 'a,b,c');
    e.setCell(32, 0, '2');
    expect(spill('=TEXTSPLIT(A32,",")', 20, 22)).toBe('c');
    expect(spill('=MUNIT(A33)', 21, 21)).toBe('1');
    expect(spill('=WRAPROWS(A1:A4,A33)', 21, 21)).toBe('4');
    expect(spill('=INDIRECT("R1C1:R2C2",FALSE())', 21, 21)).toBe('4');
    expect(spill('=REGEXEXTRACT("ab","",1)', 22, 20)).toBe('');
    expect(spill('=REGEXEXTRACT("abc","(a)(b)(c)()",2)', 20, 22)).toBe('c');
  });

  it('empty cells inside the used range do not block a spill', () => {
    const wb = new FormulaEngine();
    wb.setGrid([{ row: 0, col: 0, raw: '=SEQUENCE(2,2)' }, { row: 1, col: 0, raw: '' }, { row: 5, col: 5, raw: 'x' }]);
    expect(wb.getValue(1, 1).value).toBe('4');
  });

  it('spills right when a workbook is loaded whole, and resizes', () => {
    const wb = new FormulaEngine();
    const load = (text: string): void =>
      wb.setWorkbook(
        [
          { name: 'One', cells: [{ row: 0, col: 0, raw: '=TEXTSPLIT(B9,",")' }, { row: 1, col: 0, raw: '=INDIRECT("Two!A1:B1")' }, { row: 8, col: 1, raw: text }] },
          { name: 'Two', cells: [{ row: 0, col: 0, raw: '7' }, { row: 0, col: 1, raw: '8' }] },
        ],
        'One',
      );
    load('a,b');
    expect(wb.getValue(0, 1).value).toBe('b');
    expect(wb.getValue(1, 1).value).toBe('8');
    load('a,b,c,d');
    expect(wb.getValue(0, 3).value).toBe('d');
    load('a');
    expect(wb.getValue(0, 0).value).toBe('a');
    expect(wb.getValue(0, 1).value).toBe('');
  });
});
