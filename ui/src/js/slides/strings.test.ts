// @ts-nocheck -- runs in Node (vitest); the UI tsconfig has no Node types.
import { readFileSync, readdirSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';

const locale = (lang: string): Record<string, string> =>
  JSON.parse(readFileSync(join(__dirname, `../../../../assets/locales/${lang}.json`), 'utf8'));

describe('the texts of the presentation editor', () => {
  const used = new Map<string, string>();
  for (const f of readdirSync(__dirname).filter((n) => n.endsWith('.ts') && !n.endsWith('.test.ts'))) {
    const src = readFileSync(join(__dirname, f), 'utf8');
    for (const m of src.matchAll(/\bt\('(slides\.[\w.]+)', (['"])(.*?)\2[,)]/g)) used.set(m[1], m[3]);
    expect([...src.matchAll(/\bt\('slides\./g)].length, f).toBe([...src.matchAll(/\bt\('(slides\.[\w.]+)', (['"])(.*?)\2[,)]/g)].length);
  }

  it('are in en.json as they stand in the code', () => {
    const en = locale('en');
    expect(used.size).toBeGreaterThan(80);
    for (const [key, text] of used) expect(en[key], key).toBe(text);
    expect(Object.keys(en).filter((k) => k.startsWith('slides.') && !used.has(k))).toEqual([]);
  });

  it('are translated to German with the same placeholders', () => {
    const de = locale('de');
    const names = (s: string): string[] => [...s.matchAll(/\{\{\w+\}\}/g)].map((m) => m[0]).sort();
    for (const [key, text] of used) {
      expect(de[key], key).toBeTruthy();
      expect(names(de[key]), key).toEqual(names(text));
    }
  });
});
