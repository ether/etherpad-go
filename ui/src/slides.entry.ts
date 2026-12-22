import { startSlidesEditor } from './js/slides/slidesEditor';
import { recordCurrentDoc } from './js/recentDocs';

recordCurrentDoc();

const root = document.getElementById('slides-root');
if (root) {
  startSlidesEditor(root);
}
