// The presentation editor (/d/:pad): a slide list on the left, the slide on
// a canvas in the middle, speaker notes below. Elements are selected, moved,
// resized and rotated on the canvas; double-clicking a text box or shape
// edits its text, which several people can do in the same box at once (the
// edit becomes a changeset, see text.ts). Every change is an op sent through
// SlidesCollabClient.
import * as socketio from '../socketio';
import { unpack } from '../Changeset';
import padutils, { Cookies } from '../pad_utils';
import {
  Deck,
  LAYOUTS,
  MAX_ELEMENTS,
  MAX_SLIDES,
  SHAPES,
  cloneElement,
  cloneSlide,
  emptyText,
  newSlide,
  type DeckData,
  type ElementPatch,
  type Op,
  type Slide,
  type SlideElement,
  type Theme,
} from './model';
import { SlidesCollabClient } from './slidesCollabClient';
import { placeElement, renderSlide } from './render';
import {
  FORMATS,
  Shown,
  boxText,
  diffSplice,
  formatChangeset,
  formatsOfRange,
  listChangeset,
  listOf,
  moveCaret,
  plainText,
  replaceChangeset,
  withoutForeignAuthors,
  type Format,
  type ListKind,
} from './text';
import { SlideTextEditor, nextList } from './slideTextEditor';
import { SLIDES_CSS } from './slidesTheme';
import { ImageError, fitted, imageFiles, uploadImage } from './images';
import { openHistory, type History } from './historyPanel';
import { startShow, type Show } from './present';
import { t } from './strings';
import { NO_SNAP, bounds, snapEdges, snapMove, type Snap } from './guides';
import { SlidesChat } from './slidesChat';

interface SlidesVarsData {
  deck: DeckData;
  head: number;
  epoch: number;
  userId: string;
  userName: string;
  userColor: string;
  readonly: boolean;
  chatHead: number;
  showChat: boolean;
}

interface Presence {
  userId: string;
  name: string;
  color: string;
  slide: string;
  selected: string[];
  editing?: string;
}

const layoutNames = (): Record<string, string> => ({
  title: t('slides.layout.title', 'Title'),
  'title-content': t('slides.layout.titleContent', 'Title and content'),
  section: t('slides.layout.section', 'Section header'),
  blank: t('slides.layout.blank', 'Blank'),
});

const shapeNames = (): Record<string, string> => ({
  rect: t('slides.shape.rect', 'Rectangle'),
  roundRect: t('slides.shape.roundRect', 'Rounded rectangle'),
  ellipse: t('slides.shape.ellipse', 'Ellipse'),
  triangle: t('slides.shape.triangle', 'Triangle'),
  diamond: t('slides.shape.diamond', 'Diamond'),
  rightArrow: t('slides.shape.rightArrow', 'Arrow right'),
  leftArrow: t('slides.shape.leftArrow', 'Arrow left'),
  star5: t('slides.shape.star5', 'Star'),
  callout: t('slides.shape.callout', 'Callout'),
});

const placeholders = (): Record<string, string> => ({
  title: t('slides.placeholder.title', 'Click to add title'),
  subtitle: t('slides.placeholder.subtitle', 'Click to add subtitle'),
  body: t('slides.placeholder.body', 'Click to add text'),
});

// Fonts most computers have; a file for PowerPoint names them.
const FONTS = ['', 'Arial', 'Calibri', 'Georgia', 'Helvetica', 'Segoe UI', 'Times New Roman', 'Trebuchet MS', 'Verdana', 'Courier New'];

const newId = (): string => {
  const bytes = new Uint8Array(6);
  crypto.getRandomValues(bytes);
  return Array.from(bytes, (b) => 'abcdefghijklmnopqrstuvwxyz0123456789'[b % 36]).join('');
};

const MIN_SIZE = 8;
const MAX_TEXT = 100_000;
// tooLong: the edit makes a text longer than the server takes.
const tooLong = (changeset: string): boolean => {
  const { oldLen, newLen } = unpack(changeset);
  return newLen > MAX_TEXT && newLen > oldLen;
};
const round = (v: number): number => Math.round(v * 10) / 10;

export function startSlidesEditor(root: HTMLElement): void {
  const padId = decodeURIComponent(location.pathname.substring(location.pathname.lastIndexOf('/') + 1));
  const socket = socketio.connect('', '/', { query: { padId } });

  const style = document.createElement('style');
  style.textContent = SLIDES_CSS;
  document.head.appendChild(style);

  let collab: SlidesCollabClient | null = null;
  let me = '';
  let readOnly = false;
  let currentSlide = '';
  let selected: string[] = [];
  let editing: string | null = null; // element whose text is being edited
  let editor: SlideTextEditor | null = null;
  const others = new Map<string, Presence>();
  let history: History | null = null; // while it is open
  let clipboard: SlideElement[] = [];

  // --- layout ------------------------------------------------------------------

  root.innerHTML = '';
  root.className = 'sl-app';
  const top = el('header', 'sl-topbar');
  const titleInput = document.createElement('input');
  titleInput.className = 'sl-title';
  titleInput.placeholder = t('slides.untitled', 'Untitled presentation');
  titleInput.maxLength = 200;
  titleInput.setAttribute('aria-label', t('slides.title', 'Presentation title'));
  const tools = el('div', 'sl-tools');
  // For readers too, so not among the tools.
  const showGroup = el('div', 'sl-group sl-show-group');
  const exportLink = document.createElement('a');
  exportLink.className = 'sl-btn';
  exportLink.textContent = t('slides.download', 'Download .pptx');
  exportLink.href = `${encodeURIComponent(padId)}/export.pptx`;
  exportLink.addEventListener('click', (ev) => {
    if (!collab?.hasPending()) return;
    ev.preventDefault();
    flash(t('slides.stillSaving', 'Your last changes are still being saved. Try again in a moment.'));
  });
  showGroup.append(
    menu(t('slides.present', 'Present'), [
      ['here', t('slides.present.here', 'From this slide')],
      ['start', t('slides.present.start', 'From the beginning')],
      ['speaker', t('slides.present.speaker', 'With presenter view')],
    ], (v) => present(v)),
    exportLink,
  );
  const chat = new SlidesChat((data) => socket.emit('message', { type: 'COLLABROOM', component: 'slides', data }), (id) => others.get(id)?.color);
  showGroup.append(chat.button, button(t('slides.history', 'History'), 'sl-btn sl-history-btn', () => {
    if (!collab) return;
    stopEditing();
    history = openHistory(root, readOnly, (version) => flash(t('slides.history.restored', 'Restored: {{version}}. The history keeps what was there before.', { version })), () => { history = null; });
  }));
  // What the others see in the chat, the history and on the slide. It is the
  // name in the text pads too.
  const nameInput = document.createElement('input');
  nameInput.className = 'sl-name';
  nameInput.maxLength = 128;
  nameInput.placeholder = t('slides.name', 'Your name');
  nameInput.setAttribute('aria-label', t('slides.name', 'Your name'));
  const nameMenu = popup('', [nameInput]);
  const [nameBtn, nameList] = [...nameMenu.children] as HTMLElement[];
  nameBtn.classList.add('sl-name-btn');
  nameBtn.title = t('slides.name', 'Your name');
  nameBtn.addEventListener('click', () => {
    if (!nameList.hidden) nameInput.select();
  });
  let myName = '';
  let sentName: string | null = null; // on its way to the server
  let myColor = '';
  const showName = (name: string): void => {
    myName = name;
    sentName = null;
    if (document.activeElement !== nameInput) nameInput.value = name;
    nameBtn.textContent = `${name || t('slides.name', 'Your name')} ▾`;
  };
  showName('');
  const sendName = (name = nameInput.value.trim()): void => {
    if (name === (sentName ?? myName)) return;
    sentName = name;
    // The server takes a name only together with a colour, and answers with
    // USER_NEWINFO, which shows it.
    socket.emit('message', {
      type: 'COLLABROOM', component: 'slides',
      data: { type: 'USERINFO_UPDATE', userInfo: { userId: me, name, colorId: /^#([0-9a-f]{3}|[0-9a-f]{6})$/i.test(myColor) ? myColor : '#7c4dff' } },
    });
  };
  nameInput.addEventListener('change', () => sendName());
  nameInput.addEventListener('keydown', (ev) => {
    ev.stopPropagation();
    if (ev.isComposing || (ev.key !== 'Enter' && ev.key !== 'Escape')) return;
    ev.preventDefault(); // the button gets the focus, not the key
    if (ev.key === 'Escape') nameInput.value = sentName ?? myName;
    else sendName();
    nameList.hidden = true;
    nameBtn.focus();
  });
  // connectedAs takes what the server knows after (re)connecting. A name it
  // has not confirmed may have got lost with the connection: again.
  const connectedAs = (name: string, color: string): void => {
    const pending = sentName;
    myColor = color;
    showName(name);
    if (pending !== null) sendName(pending);
  };
  showGroup.append(nameMenu);
  top.append(titleInput, showGroup, tools);

  const main = el('div', 'sl-main');
  const sidebar = el('nav', 'sl-sidebar');
  sidebar.setAttribute('aria-label', t('slides.slides', 'Slides'));
  const thumbs = el('div', 'sl-thumbs');
  const addSlideBtn = button(`+ ${t('slides.newSlide', 'New slide')}`, 'sl-add-slide', () => addSlide('title-content'));
  sidebar.append(thumbs, addSlideBtn);

  const work = el('div', 'sl-work');
  const stage = el('div', 'sl-stage');
  const canvasHolder = el('div', 'sl-canvas');
  stage.appendChild(canvasHolder);
  const notes = document.createElement('textarea');
  notes.className = 'sl-notes';
  notes.placeholder = t('slides.notes', 'Speaker notes');
  notes.setAttribute('aria-label', t('slides.notes', 'Speaker notes'));
  work.append(stage, notes);
  main.append(sidebar, work, chat.panel);

  const status = el('footer', 'sl-status');
  const connEl = el('span', 'sl-conn');
  const flashEl = el('span', 'sl-flash');
  const countEl = el('span', 'sl-count');
  status.append(countEl, flashEl, connEl);
  root.append(top, main, status);
  connEl.textContent = t('slides.connecting', 'Connecting…');

  let flashTimer: ReturnType<typeof setTimeout> | null = null;
  const flash = (msg: string): void => {
    flashEl.textContent = msg;
    if (flashTimer) clearTimeout(flashTimer);
    flashTimer = setTimeout(() => (flashEl.textContent = ''), 5000);
  };

  // --- toolbar -------------------------------------------------------------------

  const layoutMenu = menu(t('slides.newSlide', 'New slide'), LAYOUTS.map((l) => [l, layoutNames()[l] ?? l]), (l) => addSlide(l));
  const textBtn = button(t('slides.textBox', 'Text box'), 'sl-btn', () => addTextBox());
  const shapeMenu = menu(t('slides.shape', 'Shape'), SHAPES.map((s) => [s, shapeNames()[s] ?? s]), (s) => addShape(s));
  const lineBtn = button(t('slides.line', 'Line'), 'sl-btn', () => addLine('line'));
  const arrowBtn = button(t('slides.arrow', 'Arrow'), 'sl-btn', () => addLine('arrow'));
  const frontBtn = button(t('slides.forward', 'Bring forward'), 'sl-btn', () => reorder(1));
  const backBtn = button(t('slides.backward', 'Send backward'), 'sl-btn', () => reorder(-1));
  const deleteBtn = button(t('slides.delete', 'Delete'), 'sl-btn sl-danger', () => deleteSelected());

  const fillInput = colorInput(t('slides.fill', 'Fill colour'), t('slides.fill.short', 'Fill'), (v) => patchSelected({ fill: v }, (e) => e.type === 'shape'));
  const strokeInput = colorInput(t('slides.stroke', 'Line colour'), t('slides.line', 'Line'), (v) => patchSelected({ stroke: v }, (e) => e.type === 'shape' || e.type === 'line'));
  const textColorInput = colorInput(t('slides.textColor', 'Text colour'), t('slides.textColor.short', 'Text'), (v) => patchSelected({ color: v }, (e) => e.type === 'text' || e.type === 'shape'));
  const sizeSelect = document.createElement('select');
  sizeSelect.className = 'sl-select';
  sizeSelect.title = t('slides.fontSize', 'Font size');
  for (const s of [12, 16, 20, 24, 28, 32, 36, 40, 48, 60, 72, 80, 96, 120]) sizeSelect.add(new Option(String(s), String(s)));
  sizeSelect.addEventListener('change', () =>
    patchSelected({ fontSize: Number(sizeSelect.value) }, (e) => e.type === 'text' || e.type === 'shape'),
  );
  const alignSelect = document.createElement('select');
  alignSelect.className = 'sl-select';
  alignSelect.title = t('slides.align', 'Alignment');
  for (const [v, n] of [
    ['left', t('slides.align.left', 'Left')],
    ['center', t('slides.align.center', 'Centre')],
    ['right', t('slides.align.right', 'Right')],
    ['justify', t('slides.align.justify', 'Justify')],
  ]) alignSelect.add(new Option(n, v));
  alignSelect.addEventListener('change', () => patchSelected({ align: alignSelect.value }, (e) => e.type === 'text' || e.type === 'shape'));
  const bgInput = colorInput(t('slides.background', 'Slide background'), t('slides.background.short', 'Slide'), (v) => {
    if (currentSlide) local({ type: 'setSlide', slide: currentSlide, slideProps: { background: v } });
  });

  // Character formats: of the selected text while editing, else of the whole
  // box. The buttons keep the focus (and so the selection) in the text.
  const formatButtons = FORMATS.map((f) => {
    const [label, name] = {
      bold: ['B', t('slides.bold', 'Bold')],
      italic: ['I', t('slides.italic', 'Italic')],
      underline: ['U', t('slides.underline', 'Underline')],
      strikethrough: ['S', t('slides.strikethrough', 'Strikethrough')],
    }[f];
    const b = button(label, `sl-btn sl-fmt sl-fmt-${f}`, () => toggleFormat(f), name);
    b.addEventListener('pointerdown', (ev) => ev.preventDefault());
    b.addEventListener('mousedown', (ev) => ev.preventDefault());
    return b;
  });
  // Lists: of the lines the selection touches while editing, else of all.
  const listButtons = ([['bullet', '•', t('slides.list.bullet', 'Bulleted list')], ['number', '1.', t('slides.list.number', 'Numbered list')], ['out', '⇤', t('slides.list.out', 'Less indent')], ['in', '⇥', t('slides.list.in', 'More indent')]] as const).map(
    ([to, label, name]) => {
      const b = button(label, `sl-btn sl-list-${to}`, () => changeList(to), name);
      b.addEventListener('pointerdown', (ev) => ev.preventDefault());
      b.addEventListener('mousedown', (ev) => ev.preventDefault());
      return { to, b };
    },
  );
  const undoBtn = button('↶', 'sl-btn', () => undo(), t('slides.undo', 'Undo'));
  const redoBtn = button('↷', 'sl-btn', () => redo(), t('slides.redo', 'Redo'));
  const historyGroup = el('div', 'sl-group');
  historyGroup.append(undoBtn, redoBtn);

  const insertGroup = el('div', 'sl-group');
  const imageInput = document.createElement('input');
  imageInput.type = 'file';
  imageInput.accept = 'image/*';
  imageInput.multiple = true;
  imageInput.hidden = true;
  imageInput.setAttribute('aria-label', t('slides.imageFiles', 'Image files'));
  imageInput.addEventListener('change', () => {
    void addImages(imageFiles(imageInput));
    imageInput.value = '';
  });
  const imageBtn = button(t('slides.image', 'Image'), 'sl-btn', () => imageInput.click());
  insertGroup.append(layoutMenu, textBtn, shapeMenu, lineBtn, arrowBtn, imageBtn, imageInput);
  // What an image shows, for those who cannot see it; only with one selected.
  const altInput = document.createElement('input');
  altInput.className = 'sl-alt';
  altInput.placeholder = t('slides.alt.placeholder', 'Describe the image');
  altInput.maxLength = 300;
  altInput.setAttribute('aria-label', t('slides.alt', 'Image description'));
  // Selecting something else ends the typing, so remember what it was for.
  let altFor: { slide: string; element: string } | null = null;
  altInput.addEventListener('focus', () => (altFor = selected.length === 1 ? { slide: currentSlide, element: selected[0] } : null));
  altInput.addEventListener('change', () => {
    if (altFor) local({ type: 'setElement', ...altFor, props: { alt: altInput.value.trim() } });
  });
  const arrangeGroup = el('div', 'sl-group');
  arrangeGroup.append(frontBtn, backBtn, deleteBtn);
  const styleGroup = el('div', 'sl-group');
  styleGroup.append(altInput, fillInput.wrap, strokeInput.wrap, textColorInput.wrap, ...formatButtons, ...listButtons.map((l) => l.b), sizeSelect, alignSelect, bgInput.wrap);
  // The theme: what everything looks like that has no colour or font of its own.
  const setTheme = (theme: Partial<Theme>): void => local({ type: 'setDeck', deck: { theme } });
  const themeInputs = {
    background: colorInput(t('slides.theme.background', 'Background of all slides'), t('slides.theme.background.short', 'Background'), (background) => setTheme({ background })),
    textColor: colorInput(t('slides.theme.text', 'Text colour of all slides'), t('slides.theme.text.short', 'Text colour'), (textColor) => setTheme({ textColor })),
    accent: colorInput(t('slides.theme.accent', 'Accent colour of shapes'), t('slides.theme.accent.short', 'Accent'), (accent) => setTheme({ accent })),
  };
  const fontSelect = document.createElement('select');
  fontSelect.className = 'sl-select';
  fontSelect.setAttribute('aria-label', t('slides.theme.font', 'Font of all slides'));
  for (const f of FONTS) {
    const o = new Option(f || t('slides.theme.font.default', 'Default font'), f);
    o.style.fontFamily = f;
    fontSelect.add(o);
  }
  fontSelect.addEventListener('change', () => setTheme({ font: fontSelect.value }));
  const themeMenu = popup(t('slides.theme', 'Theme'), [themeInputs.background.wrap, themeInputs.textColor.wrap, themeInputs.accent.wrap, fontSelect]);
  tools.append(historyGroup, insertGroup, arrangeGroup, styleGroup, themeMenu);

  // --- sending -------------------------------------------------------------------

  const transport = {
    send: (op: Op) =>
      socket.emit('message', {
        type: 'COLLABROOM',
        component: 'slides',
        data: { type: 'SLIDES_OP', op, baseRev: op.baseRev },
      }),
  };

  const local = (op: Op): void => {
    if (!collab || readOnly) return;
    collab.applyLocal(op);
    if (collab.hasPending()) connEl.textContent = t('slides.saving', 'Saving…');
  };

  let presenceTimer: ReturnType<typeof setTimeout> | null = null;
  const sendPresence = (): void => {
    if (presenceTimer) clearTimeout(presenceTimer);
    presenceTimer = setTimeout(() => {
      socket.emit('message', {
        type: 'COLLABROOM',
        component: 'slides',
        data: { type: 'SLIDES_PRESENCE', slide: currentSlide, selected, editing: editing ?? '' },
      });
    }, 80);
  };

  const deck = (): Deck | null => collab?.display ?? null;
  const slide = (): Slide | undefined => deck()?.slideById(currentSlide);
  const selectedElements = (): SlideElement[] => {
    const s = slide();
    return s ? s.elements.filter((e) => selected.includes(e.id)) : [];
  };

  // --- actions -------------------------------------------------------------------

  function addSlide(layout: string): void {
    const d = deck();
    if (!d || readOnly) return;
    if (d.slides.length >= MAX_SLIDES) {
      flash(t('slides.maxSlides', 'A presentation has at most {{max}} slides.', { max: MAX_SLIDES }));
      return;
    }
    const id = newId();
    const index = d.slideIndex(currentSlide) + 1;
    local({ type: 'addSlide', slide: id, index, slideData: newSlide(id, layout, d.width, d.height) });
    selectSlide(id);
  }

  function toggleHidden(id: string): void {
    const s = deck()?.slideById(id);
    if (s) local({ type: 'setSlide', slide: id, slideProps: { hidden: !s.hidden } });
  }

  let show: Show | null = null;
  function present(how: string): void {
    const d = deck();
    if (!d || show) return;
    stopEditing();
    const first = d.slides.find((s) => !s.hidden) ?? d.slides[0];
    show = startShow({
      deck: () => deck()!,
      start: how === 'start' ? first.id : currentSlide,
      speaker: how === 'speaker',
      onBlocked: () => flash(t('slides.blocked', 'The browser blocked the presenter view. Allow pop-ups for this site to use it.')),
      onEnd: (id) => {
        show = null;
        if (deck()?.slideById(id)) selectSlide(id);
      },
    });
  }

  function duplicateSlide(id: string): void {
    const d = deck();
    const s = d?.slideById(id);
    if (!d || !s || readOnly) return;
    const copy = cloneSlide(s);
    copy.id = newId();
    copy.notes = withoutForeignAuthors(copy.notes, d.pool, me);
    for (const e of copy.elements) if (e.text) e.text = withoutForeignAuthors(e.text, d.pool, me);
    local({ type: 'addSlide', slide: copy.id, index: d.slideIndex(id) + 1, slideData: copy });
    selectSlide(copy.id);
  }

  function deleteSlide(id: string): void {
    const d = deck();
    if (!d || readOnly) return;
    if (d.slides.length <= 1) {
      flash(t('slides.lastSlide', 'A presentation keeps at least one slide.'));
      return;
    }
    const i = d.slideIndex(id);
    local({ type: 'deleteSlide', slide: id });
    const next = deck()?.slides[Math.min(i, (deck()?.slides.length ?? 1) - 1)];
    if (next) selectSlide(next.id);
  }

  function insertElement(e: SlideElement): void {
    const s = slide();
    if (!s || readOnly) return;
    if (s.elements.length >= MAX_ELEMENTS) {
      flash(t('slides.maxElements', 'A slide has at most {{max}} elements.', { max: MAX_ELEMENTS }));
      return;
    }
    local({ type: 'addElement', slide: s.id, element: e.id, index: s.elements.length, elementData: e });
    select([e.id]);
  }

  function centred(w: number, h: number): { x: number; y: number; w: number; h: number } {
    const d = deck()!;
    return { x: round((d.width - w) / 2), y: round((d.height - h) / 2), w, h };
  }

  function addTextBox(): void {
    if (!deck()) return;
    const e: SlideElement = {
      id: newId(), type: 'text', ...centred(800, 120), text: emptyText(), fontSize: 36, valign: 'top',
    };
    insertElement(e);
    startEditing(e.id);
  }

  function addShape(shape: string): void {
    if (!deck()) return;
    insertElement({ id: newId(), type: 'shape', shape, ...centred(400, 300), text: emptyText(), fontSize: 36 });
  }

  function addLine(shape: string): void {
    if (!deck()) return;
    insertElement({ id: newId(), type: 'line', shape, ...centred(500, 20), strokeWidth: 4 });
  }

  // addImages stores images and puts them on the slide, around a point of it
  // or in its middle.
  async function addImages(files: File[], at?: { x: number; y: number }): Promise<void> {
    if (readOnly || files.length === 0) return;
    const slideId = currentSlide; // the person may go on meanwhile
    const added: string[] = [];
    for (const file of files) {
      flash(files.length > 1
        ? t('slides.addingImages', 'Adding image {{n}} of {{total}}…', { n: added.length + 1, total: files.length })
        : t('slides.addingImage', 'Adding the image…'));
      try {
        const image = await uploadImage(file);
        // Much may have happened meanwhile.
        const d = deck();
        const s = d?.slideById(slideId);
        if (readOnly) throw new ImageError(t('slides.image.readOnly', 'The image was not added: you may only read this presentation now.'));
        if (!d || !s) throw new ImageError(t('slides.image.slideGone', 'The image was not added: its slide was deleted meanwhile.'));
        if (s.elements.length >= MAX_ELEMENTS) throw new ImageError(t('slides.maxElements', 'A slide has at most {{max}} elements.', { max: MAX_ELEMENTS }));
        const { w, h } = fitted(image.width, image.height, d.width * 0.6, d.height * 0.6);
        const shift = added.length * 30;
        const mid = at ?? { x: d.width / 2, y: d.height / 2 };
        const e: SlideElement = {
          id: newId(), type: 'image', asset: image.hash, w, h, x: round(mid.x - w / 2 + shift), y: round(mid.y - h / 2 + shift),
        };
        local({ type: 'addElement', slide: slideId, element: e.id, index: s.elements.length, elementData: e });
        added.push(e.id);
        flash('');
      } catch (err) {
        if (!(err instanceof ImageError)) throw err;
        flash(err.message);
        break;
      }
    }
    if (added.length > 0 && currentSlide === slideId && !editing) select(added);
  }

  function deleteSelected(): void {
    const s = slide();
    if (!s || readOnly) return;
    for (const id of selected) local({ type: 'deleteElement', slide: s.id, element: id });
    select([]);
  }

  // reorder moves the selection one step up (1) or down (-1) in z-order.
  function reorder(dir: 1 | -1): void {
    const s = slide();
    if (!s || readOnly) return;
    const ids = s.elements.map((e) => e.id).filter((id) => selected.includes(id));
    const order = dir > 0 ? [...ids].reverse() : ids;
    for (const id of order) {
      const now = slide()!;
      const i = now.elements.findIndex((e) => e.id === id);
      const j = i + dir;
      if (j < 0 || j >= now.elements.length || selected.includes(now.elements[j].id)) continue;
      local({ type: 'moveElement', slide: now.id, element: id, index: j });
    }
  }

  function patchSelected(props: ElementPatch, applies: (e: SlideElement) => boolean): void {
    const s = slide();
    if (!s || readOnly) return;
    for (const e of selectedElements()) if (applies(e)) local({ type: 'setElement', slide: s.id, element: e.id, props });
  }

  function copySelected(): void {
    clipboard = selectedElements().map(cloneElement);
  }

  function paste(): void {
    const d = deck();
    const s = slide();
    if (!d || !s || readOnly || clipboard.length === 0) return;
    const ids: string[] = [];
    for (const c of clipboard) {
      const e = cloneElement(c);
      e.id = newId();
      e.x = round(e.x + 20);
      e.y = round(e.y + 20);
      if (e.text) e.text = withoutForeignAuthors(e.text, d.pool, me);
      if (slide()!.elements.length >= MAX_ELEMENTS) break;
      local({ type: 'addElement', slide: s.id, element: e.id, index: slide()!.elements.length, elementData: e });
      ids.push(e.id);
    }
    // The next paste lands further along.
    clipboard = clipboard.map((c) => ({ ...c, x: c.x + 20, y: c.y + 20 }));
    select(ids);
  }

  function toggleFormat(f: Format): void {
    if (readOnly) return;
    if (editor) {
      editor.toggle(f);
      return;
    }
    const d = deck();
    const s = slide();
    if (!d || !s) return;
    const texts = selectedElements().filter((e) => e.text && boxText(e.text) !== '');
    const on = !texts.every((e) => formatsOfRange(e.text!, 0, e.text!.text.length - 1, d.pool).has(f));
    for (const e of texts) {
      local({ type: 'text', slide: s.id, element: e.id, changeset: formatChangeset(e.text!, 0, e.text!.text.length - 1, f, on, d.pool) });
    }
  }

  // listsNow are the lists of the lines a list button would change.
  function listsNow(): string[] {
    if (editor) return editor.lists();
    const d = deck();
    return d ? selectedElements().filter((e) => e.text).flatMap((e) => new Shown(e.text, d.pool).lines.map((l) => l.list)) : [];
  }

  function changeList(button: ListKind | 'in' | 'out'): void {
    const d = deck();
    const s = slide();
    if (!d || !s || readOnly) return;
    const lists = listsNow();
    // Pressed again, a list button ends the list.
    const to = (button === 'bullet' || button === 'number') && lists.every((l) => listOf(l)?.kind === button) ? '' : button;
    if (editor) {
      editor.setList(to);
      updateTools();
      return;
    }
    collab?.ownStep();
    for (const e of selectedElements()) {
      if (!e.text) continue;
      const cs = listChangeset(e.text, 0, e.text.text.length, (l) => nextList(l, to), me, d.pool);
      if (cs && !tooLong(cs)) local({ type: 'text', slide: s.id, element: e.id, changeset: cs });
    }
    updateTools();
  }

  // showUndone goes to the slide an undone or redone step changed.
  function showUndone(ops: Op[]): void {
    const at = ops.find((op) => op.slide && deck()?.slideById(op.slide))?.slide;
    if (at && at !== currentSlide) selectSlide(at);
  }
  function undo(): void {
    if (collab && !readOnly) showUndone(collab.undo());
  }
  function redo(): void {
    if (collab && !readOnly) showUndone(collab.redo());
  }

  function nudge(dx: number, dy: number): void {
    const s = slide();
    if (!s || readOnly) return;
    for (const e of selectedElements()) local({ type: 'setElement', slide: s.id, element: e.id, props: { x: round(e.x + dx), y: round(e.y + dy) } });
  }

  // --- selection -----------------------------------------------------------------

  function selectSlide(id: string): void {
    if (id === currentSlide) return;
    stopEditing();
    currentSlide = id;
    selected = [];
    renderAll();
    sendPresence();
    thumbs.querySelector<HTMLElement>(`[data-slide="${CSS.escape(id)}"]`)?.scrollIntoView({ block: 'nearest' });
  }

  function select(ids: string[], leaveText = false): void {
    if (editing && (leaveText || !ids.includes(editing))) stopEditing();
    selected = ids;
    renderCanvas();
    updateTools();
    sendPresence();
  }

  // --- text editing -------------------------------------------------------------

  const innerOf = (id: string): HTMLElement | null =>
    canvasHolder.querySelector<HTMLElement>(`.sl-el[data-id="${CSS.escape(id)}"] .sl-text-inner`);

  function startEditing(id: string): void {
    const e = deck()?.element(currentSlide, id);
    if (!e?.text || readOnly || editing === id) return;
    stopEditing();
    selected = [id];
    renderCanvas();
    const inner = innerOf(id);
    if (!inner) return;
    inner.classList.remove('sl-placeholder');
    editing = id;
    const slideId = currentSlide;
    editor = new SlideTextEditor(inner, {
      text: () => deck()?.textOf(slideId, id),
      pool: () => deck()!.pool,
      author: me,
      commit: (changeset) => {
        if (tooLong(changeset)) {
          flash(t('slides.tooLong', 'This text is too long.'));
          editor?.sync();
          return;
        }
        local({ type: 'text', slide: slideId, element: id, changeset });
      },
      ownStep: () => collab?.ownStep(),
      undo,
      redo,
      done: () => select([id], true),
      onSelection: updateTools,
    });
    renderCanvas();
    updateTools();
    sendPresence();
  }

  function stopEditing(): void {
    if (!editing) return;
    editor?.destroy();
    editor = null;
    editing = null;
    renderCanvas();
    sendPresence();
  }

  // --- notes ---------------------------------------------------------------------

  // The notes are a plain field: the markers of lists are not shown there.
  let notesText = '';
  const notesShown = (): string => new Shown(deck()?.textOf(currentSlide, undefined), deck()!.pool).text;
  notes.addEventListener('input', () => {
    if (!currentSlide) return;
    commitTextArea();
  });
  function commitTextArea(): void {
    const d = deck();
    const target = d?.textOf(currentSlide, undefined);
    if (!d || !target) return;
    const change = diffSplice(notesShown(), notes.value);
    const place = change && new Shown(target, d.pool).replaced(change.start, change.start + change.del, change.ins);
    const cs = place && replaceChangeset(target, place.start, place.end, change.ins, me, d.pool);
    if (cs && tooLong(cs)) {
      flash(t('slides.tooLong', 'This text is too long.'));
      notes.value = notesText;
      return;
    }
    if (cs) local({ type: 'text', slide: currentSlide, changeset: cs });
    notesText = notesShown();
  }
  function syncNotes(): void {
    if (!deck()) return;
    const now = notesShown();
    if (now === notes.value) {
      notesText = now;
      return;
    }
    const focused = document.activeElement === notes;
    const start = notes.selectionStart;
    const end = notes.selectionEnd;
    notes.value = now;
    if (focused) {
      notes.selectionStart = moveCaret(notesText, now, start);
      notes.selectionEnd = moveCaret(notesText, now, end);
    }
    notesText = now;
  }

  // --- canvas --------------------------------------------------------------------

  let scale = 1;
  const fit = (): void => {
    const d = deck();
    if (!d) return;
    const pad = 32;
    const w = stage.clientWidth - pad * 2;
    const h = stage.clientHeight - pad * 2;
    scale = Math.max(0.05, Math.min(w / d.width, h / d.height));
    canvasHolder.style.width = `${d.width * scale}px`;
    canvasHolder.style.height = `${d.height * scale}px`;
    const s = canvasHolder.firstElementChild as HTMLElement | null;
    if (s) s.style.transform = `scale(${scale})`;
  };
  new ResizeObserver(fit).observe(stage);

  function renderCanvas(): void {
    const d = deck();
    const s = slide();
    if (!d || !s) return;
    const view = renderSlide(d, s);
    view.classList.add('sl-slide-main');
    // Images that are on screen stay, so that they do not flicker.
    for (const img of Array.from(view.querySelectorAll<HTMLImageElement>('.sl-image'))) {
      const id = img.closest<HTMLElement>('.sl-el')!.dataset.id!;
      const old = canvasHolder.querySelector<HTMLImageElement>(`.sl-el[data-id="${CSS.escape(id)}"] .sl-image`);
      if (!old || old.dataset.asset !== img.dataset.asset) continue;
      old.alt = img.alt;
      img.replaceWith(old);
    }
    for (const node of Array.from(view.querySelectorAll<HTMLElement>('.sl-el'))) {
      const e = s.elements.find((x) => x.id === node.dataset.id);
      const inner = node.querySelector<HTMLElement>('.sl-text-inner');
      if (e?.role && inner && boxText(e.text) === '' && e.id !== editing) {
        inner.dataset.placeholder = placeholders()[e.role] ?? '';
        inner.classList.add('sl-placeholder');
      }
    }
    view.style.transform = `scale(${scale})`;
    drawSelection(view, s);
    drawPresence(view, s);
    const inner = editing ? innerOf(editing) : null;
    if (editing && (!inner || !s.elements.some((x) => x.id === editing))) {
      // Someone deleted the box this client was typing in.
      editor?.destroy();
      editor = null;
      editing = null;
    }
    if (!editing || !inner) {
      canvasHolder.replaceChildren(view);
      return;
    }
    // Moving the edited box in the DOM would take its focus and end an input
    // method's composition: it stays where it is and the rest of the slide
    // is replaced around it.
    const keep = inner.closest<HTMLElement>('.sl-el')!;
    const old = keep.parentElement!;
    old.style.cssText = view.style.cssText;
    for (const c of Array.from(old.children)) if (c !== keep) c.remove();
    let above = false;
    for (const c of Array.from(view.children) as HTMLElement[]) {
      if (c.dataset.id !== editing) {
        if (above) old.appendChild(c);
        else old.insertBefore(c, keep);
        continue;
      }
      above = true;
      keep.style.cssText = c.style.cssText;
      keep.querySelector<HTMLElement>('.sl-text')!.style.cssText = c.querySelector<HTMLElement>('.sl-text')!.style.cssText;
      const svg = c.querySelector('svg');
      if (svg) keep.querySelector('svg')?.replaceWith(svg);
    }
    editor?.sync();
  }

  // drawSelection outlines the selected elements; one selected element gets
  // resize and rotate handles.
  function drawSelection(view: HTMLElement, s: Slide): void {
    for (const e of s.elements) {
      if (!selected.includes(e.id)) continue;
      const box = el('div', 'sl-sel');
      box.dataset.for = e.id;
      placeElement(box, e);
      box.style.setProperty('--inv', String(1 / scale));
      if (selected.length === 1 && !readOnly && editing !== e.id) {
        for (const h of ['nw', 'n', 'ne', 'e', 'se', 's', 'sw', 'w']) {
          if (e.type === 'line' && h !== 'e' && h !== 'w') continue;
          const handle = el('div', `sl-handle sl-h-${h}`);
          handle.dataset.handle = h;
          box.appendChild(handle);
        }
        const rot = el('div', 'sl-handle sl-rot');
        rot.dataset.handle = 'rot';
        rot.title = t('slides.rotate', 'Rotate (Shift: 15° steps)');
        box.appendChild(rot);
      }
      view.appendChild(box);
    }
  }

  function drawPresence(view: HTMLElement, s: Slide): void {
    for (const p of others.values()) {
      if (p.slide !== s.id) continue;
      for (const id of new Set([...p.selected, ...(p.editing ? [p.editing] : [])])) {
        const e = s.elements.find((x) => x.id === id);
        if (!e) continue;
        const box = el('div', 'sl-remote');
        placeElement(box, e);
        box.style.setProperty('--c', p.color || '#888');
        box.style.setProperty('--inv', String(1 / scale));
        const tag = el('span', 'sl-remote-name');
        tag.textContent = (p.name || t('slides.anonymous', 'Anonymous')) + (p.editing === id ? ' ✎' : '');
        box.appendChild(tag);
        view.appendChild(box);
      }
    }
  }

  // --- pointer: select, move, resize, rotate -------------------------------------

  interface Drag {
    kind: 'move' | 'resize' | 'rot';
    handle?: string;
    startX: number;
    startY: number;
    start: SlideElement[];
    moved: boolean;
    // Text to edit if the pointer goes up without having moved.
    edit?: string;
  }
  let drag: Drag | null = null;

  const toSlide = (ev: PointerEvent): { x: number; y: number } => {
    const r = canvasHolder.getBoundingClientRect();
    return { x: (ev.clientX - r.left) / scale, y: (ev.clientY - r.top) / scale };
  };

  canvasHolder.addEventListener('pointerdown', (ev) => {
    if (ev.button !== 0) return;
    const target = ev.target as HTMLElement;
    if (target.closest('.sl-editing')) return; // caret placement inside the edited text
    const s = slide();
    if (!s) return;
    const handle = target.closest<HTMLElement>('.sl-handle')?.dataset.handle;
    const hit = target.closest<HTMLElement>('.sl-el, .sl-sel');
    const id = hit?.dataset.id ?? hit?.dataset.for;
    if (!handle && !id) {
      select([]);
      return;
    }
    if (readOnly) {
      if (id) select([id]);
      return;
    }
    // A click into an empty placeholder, or into a box that was selected
    // already, starts editing its text.
    const e = s.elements.find((x) => x.id === id);
    const edit =
      id && !handle && !ev.shiftKey && e?.text && ((e.role && boxText(e.text) === '') || (selected.length === 1 && selected[0] === id))
        ? id
        : undefined;
    if (id && !handle) {
      if (ev.shiftKey) select(selected.includes(id) ? selected.filter((x) => x !== id) : [...selected, id]);
      else if (!selected.includes(id)) select([id]);
    }
    const p = toSlide(ev);
    drag = {
      kind: handle === 'rot' ? 'rot' : handle ? 'resize' : 'move',
      handle,
      startX: p.x,
      startY: p.y,
      start: selectedElements().map(cloneElement),
      moved: false,
      edit,
    };
    (document.activeElement as HTMLElement | null)?.blur();
    canvasHolder.setPointerCapture(ev.pointerId);
    ev.preventDefault();
  });

  canvasHolder.addEventListener('pointermove', (ev) => {
    if (!drag) return;
    const p = toSlide(ev);
    const dx = p.x - drag.startX;
    const dy = p.y - drag.startY;
    if (!drag.moved && Math.hypot(dx, dy) * scale < 3) return;
    drag.moved = true;
    const snap = snapFor(drag, dx, dy, ev);
    drawGuides(snap);
    for (const frame of framesFor(drag, dx + snap.dx, dy + snap.dy, p, ev.shiftKey)) {
      for (const node of canvasHolder.querySelectorAll<HTMLElement>(`[data-id="${CSS.escape(frame.id)}"], [data-for="${CSS.escape(frame.id)}"]`)) {
        placeElement(node, frame);
      }
    }
  });

  const endDrag = (ev: PointerEvent): void => {
    if (!drag) return;
    const d = drag;
    drag = null;
    if (!d.moved) {
      if (d.edit) startEditing(d.edit);
      return;
    }
    const p = toSlide(ev);
    const s = slide();
    if (!s) return;
    const snap = snapFor(d, p.x - d.startX, p.y - d.startY, ev);
    for (const f of framesFor(d, p.x - d.startX + snap.dx, p.y - d.startY + snap.dy, p, ev.shiftKey)) {
      const before = d.start.find((e) => e.id === f.id)!;
      const props: ElementPatch = {};
      for (const k of ['x', 'y', 'w', 'h', 'rot'] as const) {
        const v = round(f[k] ?? 0);
        if (v !== round(before[k] ?? 0)) props[k] = v;
      }
      if (Object.keys(props).length > 0) local({ type: 'setElement', slide: s.id, element: f.id, props });
    }
    renderCanvas();
  };
  canvasHolder.addEventListener('pointerup', endDrag);
  canvasHolder.addEventListener('pointercancel', () => {
    drag = null;
    renderCanvas();
  });

  // snapFor finds what the dragged elements line up with: the middle and the
  // edges of the slide and of the other elements. Alt switches it off.
  function snapFor(d: Drag, dx: number, dy: number, ev: PointerEvent): Snap {
    const s = slide();
    const full = deck();
    if (!s || !full || ev.altKey || d.kind === 'rot' || d.start.length === 0) return NO_SNAP;
    const own = new Set(d.start.map((e) => e.id));
    const others = [{ x: 0, y: 0, w: full.width, h: full.height }, ...s.elements.filter((e) => !own.has(e.id)).map((e) => bounds([e]))];
    const reach = 6 / scale;
    if (d.kind === 'move') return snapMove(bounds(d.start), dx, dy, others, reach);
    // Sides that keep the proportions, or of a turned element, do not go
    // where the pointer goes.
    const e = d.start[0];
    const h = d.handle ?? '';
    if (e.rot || (h.length === 2 && ev.shiftKey !== (e.type === 'image'))) return NO_SNAP;
    return snapEdges(e, h, dx, dy, others, reach);
  }

  function drawGuides(snap: Snap): void {
    const view = canvasHolder.firstElementChild;
    view?.querySelectorAll('.sl-guide').forEach((n) => n.remove());
    for (const [axis, at] of [...snap.x.map((v) => ['x', v] as const), ...snap.y.map((v) => ['y', v] as const)]) {
      const line = el('div', `sl-guide sl-guide-${axis}`);
      line.style[axis === 'x' ? 'left' : 'top'] = `${at}px`;
      line.style.setProperty('--inv', String(1 / scale));
      view?.appendChild(line);
    }
  }

  // framesFor computes where the dragged elements are now.
  function framesFor(d: Drag, dx: number, dy: number, p: { x: number; y: number }, shift: boolean): SlideElement[] {
    if (d.kind === 'move') return d.start.map((e) => ({ ...e, x: e.x + dx, y: e.y + dy }));
    const e = d.start[0];
    if (!e) return [];
    const cx = e.x + e.w / 2;
    const cy = e.y + e.h / 2;
    if (d.kind === 'rot') {
      let a = (Math.atan2(p.y - cy, p.x - cx) * 180) / Math.PI + 90;
      if (shift) a = Math.round(a / 15) * 15;
      a = ((a % 360) + 360) % 360;
      return [{ ...e, rot: a }];
    }
    // Resize in the element's own (rotated) axes, keeping the opposite
    // side where it is.
    const h = d.handle ?? '';
    const hx = h.includes('e') ? 1 : h.includes('w') ? -1 : 0;
    const hy = h.includes('s') ? 1 : h.includes('n') ? -1 : 0;
    const t = ((e.rot ?? 0) * Math.PI) / 180;
    const cos = Math.cos(t);
    const sin = Math.sin(t);
    const lx = dx * cos + dy * sin;
    const ly = -dx * sin + dy * cos;
    let w = Math.max(MIN_SIZE, e.w + hx * lx);
    let hh = e.type === 'line' ? e.h : Math.max(MIN_SIZE, e.h + hy * ly);
    // A corner keeps the proportions of an image; Shift does it for all
    // else, and lets go of them for images.
    if (shift !== (e.type === 'image') && hx !== 0 && hy !== 0 && e.w > 0 && e.h > 0) {
      const k = Math.max(w / e.w, hh / e.h);
      w = e.w * k;
      hh = e.h * k;
    }
    const ox = (hx * (w - e.w)) / 2;
    const oy = (hy * (hh - e.h)) / 2;
    const ncx = cx + ox * cos - oy * sin;
    const ncy = cy + ox * sin + oy * cos;
    return [{ ...e, x: ncx - w / 2, y: ncy - hh / 2, w, h: hh }];
  }

  canvasHolder.addEventListener('dblclick', (ev) => {
    // The pointer capture makes the canvas the event's target: look up what
    // is under the pointer.
    const id = document
      .elementsFromPoint(ev.clientX, ev.clientY)
      .map((n) => n.closest<HTMLElement>('.sl-canvas .sl-el')?.dataset.id)
      .find((x) => x !== undefined);
    if (id && !readOnly) startEditing(id);
  });

  // --- keyboard ------------------------------------------------------------------

  document.addEventListener('keydown', (ev) => {
    const t = ev.target as HTMLElement;
    if (t.closest('input, textarea, select, [contenteditable="plaintext-only"], [contenteditable="true"]')) return;
    const mod = ev.ctrlKey || ev.metaKey;
    const d = deck();
    if (!d) return;
    if ((ev.key === 'Delete' || ev.key === 'Backspace') && !readOnly) {
      ev.preventDefault();
      if (selected.length > 0) deleteSelected();
      else if (t.closest('.sl-sidebar')) deleteSlide(currentSlide);
      return;
    }
    if (ev.key === 'Escape') {
      select([]);
      return;
    }
    if (ev.key === 'Enter' && !mod && selected.length === 1) {
      ev.preventDefault();
      startEditing(selected[0]);
      return;
    }
    if (ev.key.startsWith('Arrow') && selected.length > 0 && !readOnly) {
      ev.preventDefault();
      const step = ev.shiftKey ? 10 : 1;
      nudge(ev.key === 'ArrowLeft' ? -step : ev.key === 'ArrowRight' ? step : 0, ev.key === 'ArrowUp' ? -step : ev.key === 'ArrowDown' ? step : 0);
      return;
    }
    if (ev.key === 'PageDown' || ev.key === 'PageUp' || (selected.length === 0 && (ev.key === 'ArrowDown' || ev.key === 'ArrowUp'))) {
      const i = d.slideIndex(currentSlide) + (ev.key === 'PageDown' || ev.key === 'ArrowDown' ? 1 : -1);
      if (i >= 0 && i < d.slides.length) {
        ev.preventDefault();
        selectSlide(d.slides[i].id);
      }
      return;
    }
    if (mod && ev.key === 'Enter') {
      ev.preventDefault();
      present('here');
      return;
    }
    if (mod && !ev.altKey && /^[zybiu]$/i.test(ev.key)) {
      ev.preventDefault();
      const key = ev.key.toLowerCase();
      if (key === 'z' && !ev.shiftKey) undo();
      else if (key === 'z' || key === 'y') redo();
      else toggleFormat(key === 'b' ? 'bold' : key === 'i' ? 'italic' : 'underline');
      return;
    }
    if (mod && ev.key.toLowerCase() === 'a') {
      ev.preventDefault();
      select(slide()?.elements.map((e) => e.id) ?? []);
      return;
    }
    if (mod && ev.key.toLowerCase() === 'd' && !readOnly) {
      ev.preventDefault();
      if (selected.length > 0) {
        copySelected();
        paste();
      } else duplicateSlide(currentSlide);
    }
  });

  // The clipboard. Copied elements stay in this page; the system's clipboard
  // gets their texts, and by those pasting tells whether they are still what
  // was copied last, or something from elsewhere.
  let copiedText = '';
  const inField = (ev: Event): boolean =>
    !!(ev.target as HTMLElement | null)?.closest?.('input, textarea, select, [contenteditable="plaintext-only"], [contenteditable="true"]');
  const onCopy = (ev: ClipboardEvent): void => {
    if (inField(ev) || selected.length === 0) return;
    ev.preventDefault();
    copySelected();
    copiedText = clipboard.map((e) => plainText(e.text, deck()!.pool)).filter(Boolean).join('\n') || 'Etherpad slide elements';
    ev.clipboardData?.setData('text/plain', copiedText);
    if (ev.type === 'cut') deleteSelected();
  };
  document.addEventListener('copy', onCopy);
  document.addEventListener('cut', onCopy);
  document.addEventListener('paste', (ev) => {
    if (inField(ev) || readOnly || show) return;
    const files = imageFiles(ev.clipboardData);
    if (files.length > 0) {
      ev.preventDefault();
      void addImages(files);
    } else if (clipboard.length > 0 && ev.clipboardData?.getData('text/plain').replace(/\r\n/g, '\n') === copiedText) {
      ev.preventDefault();
      paste();
    }
  });

  // Images can be dropped on the slide.
  stage.addEventListener('dragover', (ev) => {
    if (readOnly || !ev.dataTransfer?.types.includes('Files')) return;
    ev.preventDefault();
    ev.dataTransfer.dropEffect = 'copy';
  });
  stage.addEventListener('drop', (ev) => {
    if (!ev.dataTransfer?.types.includes('Files')) return;
    ev.preventDefault(); // or the browser would leave for the file
    const r = canvasHolder.getBoundingClientRect();
    void addImages(imageFiles(ev.dataTransfer), { x: (ev.clientX - r.left) / scale, y: (ev.clientY - r.top) / scale });
  });

  // --- slide list ----------------------------------------------------------------

  let dragSlide: string | null = null;
  const thumbCache = new Map<string, { key: string; node: HTMLElement }>();
  const narrow = window.matchMedia('(max-width: 700px)');
  narrow.addEventListener('change', () => renderThumbs());

  function renderThumbs(): void {
    const d = deck();
    if (!d) return;
    if (dragSlide) return; // changing the list would end the drag; dragend draws it
    const THUMB_W = narrow.matches ? 88 : 176;
    const k = THUMB_W / d.width;
    const seen = new Set<string>();
    const nodes: HTMLElement[] = [];
    d.slides.forEach((s, i) => {
      seen.add(s.id);
      const key = JSON.stringify([s, d.theme, d.width, d.height, THUMB_W, readOnly]);
      // A slide keeps its list entry for good - someone may be pressing or
      // dragging it - and only the picture in it is drawn again.
      let entry = thumbCache.get(s.id);
      if (!entry) {
        const node = el('div', 'sl-thumb');
        node.dataset.slide = s.id;
        node.tabIndex = 0;
        const actions = el('div', 'sl-thumb-actions');
        actions.append(
          button('◌', 'sl-mini sl-hide', (ev) => {
            ev.stopPropagation();
            toggleHidden(s.id);
          }, t('slides.hideSlide', 'Hide slide when presenting')),
          button('⧉', 'sl-mini', (ev) => {
            ev.stopPropagation();
            duplicateSlide(s.id);
          }, t('slides.duplicateSlide', 'Duplicate slide')),
          button('✕', 'sl-mini', (ev) => {
            ev.stopPropagation();
            deleteSlide(s.id);
          }, t('slides.deleteSlide', 'Delete slide')),
        );
        node.append(el('span', 'sl-thumb-num'), el('div', 'sl-thumb-frame'), el('div', 'sl-thumb-dots'), actions);
        entry = { key: '', node };
        thumbCache.set(s.id, entry);
      }
      if (entry.key !== key) {
        entry.key = key;
        entry.node.draggable = !readOnly;
        const frame = entry.node.querySelector<HTMLElement>('.sl-thumb-frame')!;
        frame.style.width = `${THUMB_W}px`;
        frame.style.height = `${d.height * k}px`;
        const view = renderSlide(d, s);
        view.style.transform = `scale(${k})`;
        frame.replaceChildren(view);
      }
      entry.node.querySelector('.sl-thumb-num')!.textContent = String(i + 1);
      entry.node.classList.toggle('sl-current', s.id === currentSlide);
      entry.node.classList.toggle('sl-hidden', !!s.hidden);
      const hide = entry.node.querySelector<HTMLElement>('.sl-hide')!;
      hide.title = s.hidden ? t('slides.showSlide', 'Show slide when presenting') : t('slides.hideSlide', 'Hide slide when presenting');
      hide.setAttribute('aria-label', hide.title);
      hide.setAttribute('aria-pressed', String(!!s.hidden));
      const dots = entry.node.querySelector('.sl-thumb-dots')!;
      dots.textContent = '';
      for (const p of others.values()) {
        if (p.slide !== s.id) continue;
        const dot = el('span', 'sl-dot');
        dot.style.background = p.color || '#888';
        dot.title = p.name || t('slides.anonymous', 'Anonymous');
        dots.appendChild(dot);
      }
      nodes.push(entry.node);
    });
    for (const id of thumbCache.keys()) if (!seen.has(id)) thumbCache.delete(id);
    const same = thumbs.children.length === nodes.length && nodes.every((n, i) => thumbs.children[i] === n);
    if (!same) thumbs.replaceChildren(...nodes);
  }

  thumbs.addEventListener('click', (ev) => {
    const node = (ev.target as HTMLElement).closest<HTMLElement>('.sl-thumb');
    if (node?.dataset.slide) selectSlide(node.dataset.slide);
  });
  thumbs.addEventListener('keydown', (ev) => {
    const node = (ev.target as HTMLElement).closest<HTMLElement>('.sl-thumb');
    if (node?.dataset.slide && (ev.key === 'Enter' || ev.key === ' ')) {
      ev.preventDefault();
      selectSlide(node.dataset.slide);
    }
  });
  thumbs.addEventListener('dragstart', (ev) => {
    const node = (ev.target as HTMLElement).closest<HTMLElement>('.sl-thumb');
    dragSlide = node?.dataset.slide ?? null;
    ev.dataTransfer?.setData('text/plain', dragSlide ?? '');
  });
  thumbs.addEventListener('dragover', (ev) => {
    if (!dragSlide) return;
    ev.preventDefault();
    const node = (ev.target as HTMLElement).closest<HTMLElement>('.sl-thumb');
    for (const n of thumbs.querySelectorAll('.sl-drop-before, .sl-drop-after')) n.classList.remove('sl-drop-before', 'sl-drop-after');
    if (node) {
      const r = node.getBoundingClientRect();
      node.classList.add(ev.clientY < r.top + r.height / 2 ? 'sl-drop-before' : 'sl-drop-after');
    }
  });
  thumbs.addEventListener('drop', (ev) => {
    ev.preventDefault();
    const node = (ev.target as HTMLElement).closest<HTMLElement>('.sl-thumb');
    for (const n of thumbs.querySelectorAll('.sl-drop-before, .sl-drop-after')) n.classList.remove('sl-drop-before', 'sl-drop-after');
    const d = deck();
    const id = dragSlide;
    dragSlide = null;
    if (!d || !node?.dataset.slide || !id || node.dataset.slide === id) return;
    const r = node.getBoundingClientRect();
    let to = d.slideIndex(node.dataset.slide) + (ev.clientY < r.top + r.height / 2 ? 0 : 1);
    if (d.slideIndex(id) < to) to--; // the index counts without the moved slide
    local({ type: 'moveSlide', slide: id, index: to });
  });
  thumbs.addEventListener('dragend', () => {
    dragSlide = null;
    renderThumbs();
  });

  // --- title ---------------------------------------------------------------------

  titleInput.addEventListener('change', () => {
    const v = titleInput.value.trim();
    if (deck() && v !== deck()!.title) local({ type: 'setDeck', deck: { title: v } });
  });

  // --- render --------------------------------------------------------------------

  function updateTools(): void {
    const d = deck();
    const els = selectedElements();
    const has = els.length > 0;
    const images = els.filter((e) => e.type === 'image');
    altInput.hidden = images.length !== 1;
    if (images.length === 1 && document.activeElement !== altInput) altInput.value = images[0].alt ?? '';
    for (const b of [frontBtn, backBtn, deleteBtn]) b.disabled = !has || readOnly;
    const first = els[0];
    const texty = els.some((e) => e.type === 'text' || e.type === 'shape');
    undoBtn.disabled = !collab?.canUndo();
    redoBtn.disabled = !collab?.canRedo();
    const withText = els.filter((e) => e.text && boxText(e.text) !== '');
    formatButtons.forEach((b, i) => {
      b.disabled = readOnly || (!editor && withText.length === 0);
      const on = editor
        ? editor.formats().has(FORMATS[i])
        : withText.length > 0 && withText.every((e) => formatsOfRange(e.text!, 0, e.text!.text.length - 1, d!.pool).has(FORMATS[i]));
      b.setAttribute('aria-pressed', String(on));
    });
    const lists = listsNow();
    for (const { to, b } of listButtons) {
      b.disabled = readOnly || lists.length === 0 || (to === 'out' && lists.every((l) => l === ''));
      if (to === 'bullet' || to === 'number') {
        b.setAttribute('aria-pressed', String(lists.length > 0 && lists.every((l) => listOf(l)?.kind === to)));
      }
    }
    fillInput.input.disabled = !els.some((e) => e.type === 'shape') || readOnly;
    strokeInput.input.disabled = !els.some((e) => e.type === 'shape' || e.type === 'line') || readOnly;
    textColorInput.input.disabled = !texty || readOnly;
    sizeSelect.disabled = !texty || readOnly;
    alignSelect.disabled = !texty || readOnly;
    if (first) {
      setColor(fillInput.input, first.fill || d?.theme.accent || '#4a6cf7');
      setColor(strokeInput.input, first.stroke || '#333333');
      setColor(textColorInput.input, first.color || d?.theme.textColor || '#1a2230');
      const size = String(first.fontSize || 36);
      if (![...sizeSelect.options].some((o) => o.value === size)) sizeSelect.add(new Option(size, size));
      sizeSelect.value = size;
      alignSelect.value = first.align || (first.type === 'shape' ? 'center' : 'left');
    }
    if (d) {
      setColor(themeInputs.background.input, d.theme.background || '#ffffff');
      setColor(themeInputs.textColor.input, d.theme.textColor || '#1a2230');
      setColor(themeInputs.accent.input, d.theme.accent || '#4a6cf7');
      const font = d.theme.font ?? '';
      if (![...fontSelect.options].some((o) => o.value === font)) fontSelect.add(new Option(font, font));
      fontSelect.value = font;
    }
    setColor(bgInput.input, slide()?.background || d?.theme.background || '#ffffff');
    countEl.textContent = d ? t('slides.count', 'Slide {{n}} of {{total}}', { n: d.slideIndex(currentSlide) + 1, total: d.slides.length }) : '';
  }

  // While typing, the thumbnails follow a moment later: drawing them all for
  // every keystroke would be felt in a long deck.
  let thumbsTimer: ReturnType<typeof setTimeout> | null = null;
  function renderThumbsSoon(): void {
    if (thumbsTimer) return;
    thumbsTimer = setTimeout(() => {
      thumbsTimer = null;
      renderThumbs();
    }, 120);
  }

  let lastIndex = 0;
  function renderAll(soon = false): void {
    const d = deck();
    if (!d) return;
    if (!d.slideById(currentSlide)) {
      // Someone deleted the slide on screen: show the one in its place.
      currentSlide = d.slides[Math.min(lastIndex, d.slides.length - 1)]?.id ?? '';
    }
    lastIndex = Math.max(0, d.slideIndex(currentSlide));
    const s = slide();
    if (s) selected = selected.filter((id) => s.elements.some((e) => e.id === id));
    if (document.activeElement !== titleInput) titleInput.value = d.title;
    document.title = `${d.title || padId} — Presentation`;
    if (soon) renderThumbsSoon();
    else renderThumbs();
    renderCanvas();
    fit();
    show?.update();
    syncNotes();
    updateTools();
  }

  // --- connection ----------------------------------------------------------------

  function init(data: SlidesVarsData): void {
    const deckObj = Deck.fromData(data.deck);
    // Edits the server had not confirmed when it started the deck over.
    const carried = collab?.unconfirmed();
    collab?.disconnected();
    stopEditing();
    collab = new SlidesCollabClient(deckObj, data.head, data.epoch, transport, data.userId);
    me = data.userId;
    connectedAs(data.userName, data.userColor);
    readOnly = data.readonly;
    root.classList.toggle('sl-readonly', readOnly);
    titleInput.readOnly = readOnly;
    notes.readOnly = readOnly;
    addSlideBtn.hidden = readOnly;
    tools.hidden = readOnly;
    connEl.textContent = readOnly ? t('slides.readOnly', 'Read only') : t('slides.saved', 'Saved');
    if (!currentSlide || !deckObj.slideById(currentSlide)) currentSlide = deckObj.slides[0]?.id ?? '';
    chat.start(data);
    renderAll();
    history?.changed(); // the presentation was replaced
    collab.onChange = (remote) => {
      history?.changed();
      renderAll(!remote);
    };
    if (carried && carried.ops.length > 0 && !readOnly) {
      const lost = collab.requeue(carried);
      if (lost > 0) flash(t('slides.replaced', 'The presentation was replaced on the server; {{lost}} of your last changes no longer fit.', { lost }));
    }
    sendPresence();
  }

  const token = (): string => {
    const legacy = Cookies.get('token');
    return legacy != null && padutils.isValidAuthorToken(legacy) ? legacy : '';
  };
  const sendClientReady = (reconnect: boolean): void => {
    socket.emit('message', {
      component: 'slides',
      type: 'CLIENT_READY',
      padId,
      token: token(),
      userInfo: { colorId: null, name: null },
      ...(reconnect && collab ? { reconnect: true, client_rev: collab.rev, deckEpoch: collab.epoch } : {}),
    });
  };
  socket.on('connect', () => sendClientReady(false));
  // Ask for the deck again, keeping what is not confirmed (see init).
  const startOver = (): void => {
    collab?.disconnected();
    sendClientReady(false);
  };
  socket.on('reconnect', () => sendClientReady(true));
  socket.on('disconnect', () => {
    collab?.disconnected();
    // Who is still there, they say themselves once this client is back.
    others.clear();
    renderAll();
    connEl.textContent = t('slides.reconnecting', 'Reconnecting… your changes are kept.');
  });
  socket.on('reconnect_failed', () => {
    connEl.textContent = t('slides.offline', 'Offline.');
  });
  window.addEventListener('beforeunload', (e) => {
    if (collab?.hasPending()) {
      e.preventDefault();
      e.returnValue = '';
    }
  });

  socket.on('message', (msg: { type?: string; data?: any; disconnect?: unknown }) => {
    if (!msg || typeof msg !== 'object') return;
    if (typeof msg.disconnect === 'string') {
      collab?.disconnected();
      connEl.textContent = t('slides.disconnected', 'Disconnected by the server.');
      return;
    }
    if (msg.type === 'SLIDES_VARS') {
      init(msg.data as SlidesVarsData);
      return;
    }
    if (msg.type !== 'COLLABROOM' || !msg.data) return;
    const d = msg.data;
    switch (d.type) {
      case 'ACCEPT_SLIDES_OP':
        collab?.onAccept(d.newRev, d.cid);
        if (collab && !collab.hasPending()) connEl.textContent = t('slides.saved', 'Saved');
        break;
      case 'REJECT_SLIDES_OP':
        collab?.onReject(d.cid);
        flash(t('slides.refused', 'The server refused a change; it was undone.'));
        break;
      case 'NEW_SLIDES_OP':
        try {
          collab?.onRemote(d.op as Op, d.newRev);
        } catch (err) {
          console.error('slides op failed, loading the deck again', err);
          startOver();
        }
        break;
      case 'SLIDES_CAUGHT_UP':
        connEl.textContent = t('slides.saved', 'Saved');
        collab?.resume();
        connectedAs(d.userName ?? '', d.userColor ?? '');
        chat.catchUp();
        if (collab?.hasPending()) connEl.textContent = t('slides.saving', 'Saving…');
        sendPresence();
        break;
      case 'CHAT_MESSAGE':
        chat.receive([d.message], true);
        break;
      case 'CHAT_MESSAGES':
        chat.receive(d.messages ?? [], false);
        break;
      case 'USER_NEWINFO':
        if (d.userInfo?.userId === me) {
          myColor = d.userInfo.colorId || myColor;
          showName(d.userInfo.name ?? '');
        }
        if (d.userInfo?.userId) chat.named(d.userInfo.userId, d.userInfo.name ?? '');
        // Someone came (back): tell them where this client is.
        sendPresence();
        break;
      case 'SLIDES_PRESENCE': {
        const p = d as Presence;
        if (p.userId === me) break;
      others.set(p.userId, { ...p, selected: p.selected ?? [] });
        renderThumbs();
        renderCanvas();
        break;
      }
      case 'USER_LEAVE':
        if (d.userInfo?.userId && others.delete(d.userInfo.userId)) {
          renderThumbs();
          renderCanvas();
        }
        break;
      case 'SLIDES_RELOAD':
        startOver();
        break;
      case 'SLIDES_WRONG_TYPE':
        root.innerHTML = '';
        root.appendChild(wrongType(padId, String(d.documentType ?? '')));
        socket.disconnect();
        break;
    }
  });
}

// --- small DOM helpers -------------------------------------------------------------

function el(tag: string, cls: string): HTMLElement {
  const e = document.createElement(tag);
  e.className = cls;
  return e;
}

function button(label: string, cls: string, onClick: (ev: MouseEvent) => void, title?: string): HTMLButtonElement {
  const b = document.createElement('button');
  b.type = 'button';
  b.className = cls;
  b.textContent = label;
  if (title) {
    b.title = title;
    b.setAttribute('aria-label', title);
  }
  b.addEventListener('click', onClick);
  return b;
}

function menu(label: string, items: Array<[string, string]>, onPick: (value: string) => void): HTMLElement {
  const nodes = items.map(([value, name]) => {
    const item = button(name, 'sl-menu-item', () => {
      item.parentElement!.hidden = true;
      onPick(value);
    });
    item.setAttribute('role', 'menuitem');
    return item;
  });
  const wrap = popup(label, nodes);
  wrap.querySelector('button')!.setAttribute('aria-haspopup', 'menu');
  wrap.querySelector('.sl-menu-list')!.setAttribute('role', 'menu');
  return wrap;
}

// popup is a button that opens a small box below it.
function popup(label: string, content: HTMLElement[]): HTMLElement {
  const wrap = el('div', 'sl-menu');
  const list = el('div', 'sl-menu-list');
  list.hidden = true;
  list.append(...content);
  const b = button(`${label} ▾`, 'sl-btn', () => {
    list.hidden = !list.hidden;
    list.classList.remove('sl-menu-end');
    if (!list.hidden) list.classList.toggle('sl-menu-end', list.getBoundingClientRect().right > window.innerWidth);
  });
  document.addEventListener('pointerdown', (ev) => {
    if (!wrap.contains(ev.target as Node)) list.hidden = true;
  });
  wrap.append(b, list);
  return wrap;
}

function colorInput(label: string, short: string, onPick: (v: string) => void): { wrap: HTMLElement; input: HTMLInputElement } {
  const wrap = document.createElement('label');
  wrap.className = 'sl-color';
  wrap.title = label;
  const input = document.createElement('input');
  input.type = 'color';
  input.setAttribute('aria-label', label);
  input.addEventListener('change', () => onPick(input.value));
  const span = el('span', 'sl-color-label');
  span.textContent = short;
  wrap.append(input, span);
  return { wrap, input };
}

function setColor(input: HTMLInputElement, v: string): void {
  if (/^#[0-9a-fA-F]{6}$/.test(v)) input.value = v.toLowerCase();
  else if (/^#[0-9a-fA-F]{3}$/.test(v)) input.value = `#${v[1]}${v[1]}${v[2]}${v[2]}${v[3]}${v[3]}`.toLowerCase();
}

function wrongType(padId: string, type: string): HTMLElement {
  const box = el('div', 'sl-wrong');
  const h = document.createElement('h1');
  h.textContent = t('slides.taken', 'This name is taken');
  const p = document.createElement('p');
  p.textContent = type === 'sheet'
    ? t('slides.taken.sheet', '"{{name}}" is a spreadsheet, not a presentation.', { name: padId })
    : t('slides.taken.pad', '"{{name}}" is a text pad, not a presentation.', { name: padId });
  const a = document.createElement('a');
  a.href = `../${type === 'sheet' ? 's' : 'p'}/${encodeURIComponent(padId)}`;
  a.textContent = t('slides.taken.open', 'Open it');
  box.append(h, p, a);
  return box;
}
