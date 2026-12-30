import i18n from './js/i18n';
import './js/l10n';
import { startSlidesEditor } from './js/slides/slidesEditor';
import { useTranslations } from './js/slides/strings';
import { recordCurrentDoc } from './js/recentDocs';

recordCurrentDoc();

const root = document.getElementById('slides-root');
if (root) {
  // In the browser's language, or the one chosen for the pads; without one
  // when it takes too long.
  let started = false;
  const start = (): void => {
    if (started) return;
    started = true;
    useTranslations(i18n.translations);
    startSlidesEditor(root);
  };
  i18n.mt.bind('localized', start);
  setTimeout(start, 3000);
}
