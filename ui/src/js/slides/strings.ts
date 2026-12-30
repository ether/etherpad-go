// The texts of the presentation editor. The keys are in assets/locales; the
// English text stands where it is used too, for when the languages do not
// load.
let translations: ReadonlyMap<string, string> = new Map();

export const useTranslations = (texts: ReadonlyMap<string, string>): void => {
  translations = texts;
};

export function t(key: string, english: string, vars?: Record<string, string | number>): string {
  const text = translations.get(key) ?? english;
  return vars ? text.replace(/\{\{(\w+)\}\}/g, (all, name: string) => String(vars[name] ?? all)) : text;
}
