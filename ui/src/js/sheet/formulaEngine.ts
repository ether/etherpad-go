import { HyperFormula, type ExportedChange, type ExportedCellChange } from 'hyperformula';
import { registerExcelFunctions } from './excelFunctions';
import { DYNAMIC_SIZE_FORMULA } from './moreFunctions';

export interface CellResult {
  value: string;
  type: 'number' | 'text' | 'bool' | 'error' | 'empty';
}

export interface SetCellResult extends CellResult {
  // cells whose computed value changed as a result (dependents), incl. the set cell
  changed: Array<{ row: number; col: number }>;
}

// FormulaEngine wraps HyperFormula (GPLv3 — accepted in plan 1) behind a small
// interface so the engine stays swappable. raw is the source of truth; this
// derives the computed value/type, exactly the model in the design spec.
type EngineCells = Array<{ row: number; col: number; raw: string }>;

export interface EngineSheet {
  name: string;
  // A function is only called when the sheet has to be loaded.
  cells: EngineCells | (() => EngineCells);
  // Changes whenever the content does (e.g. a per-sheet stamp plus the live
  // edits); an unchanged key skips the sheet without reading its cells.
  key?: string;
}

export class FormulaEngine {
  private hf: HyperFormula;
  private sheetId: number;
  // Workbook mirror: sheet names in order and the content last loaded per
  // sheet, so an unchanged sheet is not loaded again.
  private names: string[] = ['Sheet1'];
  private loaded = new Map<string, string>();
  // Formulas whose spill size depends on values, per sheet id.
  private dynamic = new Map<number, EngineCells>();
  // version changes whenever computed values may have: charts compare it
  // instead of reading their cells again.
  version = 0;

  constructor() {
    registerExcelFunctions();
    this.hf = HyperFormula.buildEmpty({ licenseKey: 'gpl-v3' });
    const name = this.hf.addSheet('Sheet1');
    this.sheetId = this.hf.getSheetId(name) as number;
  }

  // setWorkbook loads every sheet, so formulas can reference other sheets
  // (=Sheet2!A1, ='My Data'!B2), and makes `active` the sheet getValue reads.
  setWorkbook(sheets: EngineSheet[], active: string): void {
    const names = sheets.map((s) => s.name);
    if (names.length === 0) return;
    if (names.join('\u0000') !== this.names.join('\u0000')) {
      // Sheets added, removed, renamed or moved: start over.
      this.hf.destroy();
      this.hf = HyperFormula.buildEmpty({ licenseKey: 'gpl-v3' });
      this.loaded.clear();
      this.dynamic.clear();
      for (const name of names) {
        try {
          this.hf.addSheet(name);
        } catch {
          // A name HyperFormula refuses (or a duplicate): the sheet is
          // still computed, it just cannot be referenced by name.
          this.hf.addSheet();
        }
      }
      this.names = names;
      this.version++;
    }
    const ids = this.hf.getSheetNames().map((n) => this.hf.getSheetId(n) as number);
    const before = this.version;
    this.hf.batch(() => {
      sheets.forEach((s, i) => {
        const slot = String(i);
        if (s.key !== undefined && this.loaded.get(slot) === `k:${s.key}`) return;
        const grid = toGrid(typeof s.cells === 'function' ? s.cells() : s.cells);
        const sig = s.key !== undefined ? `k:${s.key}` : JSON.stringify(grid);
        if (this.loaded.get(slot) === sig) return;
        this.loaded.set(slot, sig);
        this.hf.setSheetContent(ids[i], grid);
        this.noteDynamic(ids[i], grid);
        this.version++;
      });
    });
    if (this.version !== before) this.resizeDynamic();
    const i = names.indexOf(active);
    const next = ids[i >= 0 ? i : 0];
    if (next !== this.sheetId) this.version++;
    this.sheetId = next;
  }

  private noteDynamic(sheet: number, grid: Array<Array<string | null>>): void {
    const found: EngineCells = [];
    grid.forEach((cells, row) =>
      cells.forEach((raw, col) => {
        if (raw?.trimStart().startsWith('=') && DYNAMIC_SIZE_FORMULA.test(raw)) found.push({ row, col, raw });
      }),
    );
    if (found.length > 0) this.dynamic.set(sheet, found);
    else this.dynamic.delete(sheet);
  }

  // resizeDynamic enters the formulas whose spill size depends on values
  // again: HyperFormula fixes the size when a formula is entered, which
  // during loading is before the cells it reads have theirs. The second pass
  // is for formulas that read another one's result.
  private resizeDynamic(): void {
    if (this.dynamic.size === 0) return;
    const count = [...this.dynamic.values()].reduce((n, cells) => n + cells.length, 0);
    for (let pass = 0; pass < Math.min(count, 2); pass++) {
      for (const [sheet, cells] of this.dynamic) {
        for (const { row, col, raw } of cells) this.hf.setCellContents({ sheet, row, col }, raw);
      }
    }
  }

  private mapType(row: number, col: number): CellResult['type'] {
    switch (this.hf.getCellValueType({ sheet: this.sheetId, row, col })) {
      case 'NUMBER':
        return 'number';
      case 'BOOLEAN':
        return 'bool';
      case 'ERROR':
        return 'error';
      case 'EMPTY':
        return 'empty';
      default:
        return 'text';
    }
  }

  // height is the number of rows the active sheet uses, spilled arrays
  // included.
  height(): number {
    return this.hf.getSheetDimensions(this.sheetId).height;
  }

  getValue(row: number, col: number): CellResult {
    const v = this.hf.getCellValue({ sheet: this.sheetId, row, col });
    const type = this.mapType(row, col);
    return { value: v == null ? '' : String(v), type };
  }

  // setGrid replaces the whole sheet content from a list of populated cells,
  // keeping the engine in sync with the collaborative workbook state (cells
  // removed by structural ops are dropped because the grid is rebuilt).
  setGrid(cells: Array<{ row: number; col: number; raw: string }>): void {
    const grid = toGrid(cells);
    this.hf.setSheetContent(this.sheetId, grid);
    this.noteDynamic(this.sheetId, grid);
    this.resizeDynamic();
    this.loaded.clear();
    this.version++;
  }

  // setCell sets the raw content and returns its computed result plus the list
  // of cells whose values changed (for targeted re-render).
  setCell(row: number, col: number, raw: string): SetCellResult {
    const changes: ExportedChange[] = this.hf.setCellContents({ sheet: this.sheetId, row, col }, raw);
    const changed = changes
      .filter((c): c is ExportedCellChange => 'address' in c && c.address.sheet === this.sheetId)
      .map((c) => ({ row: c.address.row, col: c.address.col }));
    return { ...this.getValue(row, col), changed };
  }

  // functionNames returns the HyperFormula-registered function names (for the
  // formula bar's autocomplete). Uses the default 'enGB' language pack that
  // buildEmpty registers.
  functionNames(): string[] {
    return HyperFormula.getRegisteredFunctionNames('enGB');
  }
}

// toGrid lays the cells out as HyperFormula's sheet content. Cells without
// content are null: an empty string counts as a value there and would block
// the arrays that spill over it.
function toGrid(cells: Array<{ row: number; col: number; raw: string }>): Array<Array<string | null>> {
  let maxRow = -1;
  let maxCol = -1;
  for (const c of cells) {
    if (c.row > maxRow) maxRow = c.row;
    if (c.col > maxCol) maxCol = c.col;
  }
  const grid: Array<Array<string | null>> = [];
  for (let r = 0; r <= maxRow; r++) {
    grid.push(new Array<string | null>(maxCol + 1).fill(null));
  }
  for (const c of cells) {
    grid[c.row][c.col] = c.raw === '' ? null : c.raw;
  }
  return grid;
}
