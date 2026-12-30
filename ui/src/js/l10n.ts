import html10n from './i18n';


// Set language for l10n
let regexpLang: string | undefined;
let language = document.cookie.match(/language=((\w{2,3})(-\w+)?)/);
if (language) regexpLang = language[1];

// "de" for a browser set to "de-DE": most languages come without a region.
const languages = [regexpLang, navigator.language, navigator.language?.split('-')[0], 'en'];

html10n.mt.bind('indexed', () => {
  console.log('Navigator language', navigator.language)
  console.log('Localizing things', languages)
  html10n.localize(languages);
});

html10n.mt.bind('localized', () => {
  document.documentElement.lang = html10n.getLanguage()!;
  document.documentElement.dir = html10n.getDirection()!;
});
