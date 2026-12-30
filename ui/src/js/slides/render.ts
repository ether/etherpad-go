// Drawing slides: one element is a positioned box (rotated about its centre)
// with an SVG for its shape or line and a text layer on top. The editor
// canvas, the thumbnails and later the presenter all use this.
import type { Deck, Slide, SlideElement } from './model';
import { t } from './strings';
import { assetUrl } from './images';
import { renderText } from './text';

const SVG = 'http://www.w3.org/2000/svg';

export const DEFAULT_FONT = 'system-ui, -apple-system, "Segoe UI", Roboto, sans-serif';

// shapePath is the outline of a shape in a w x h box.
export function shapePath(shape: string, w: number, h: number): string {
  switch (shape) {
    case 'roundRect': {
      const r = Math.min(w, h) * 0.16;
      return `M${r},0H${w - r}Q${w},0 ${w},${r}V${h - r}Q${w},${h} ${w - r},${h}H${r}Q0,${h} 0,${h - r}V${r}Q0,0 ${r},0Z`;
    }
    case 'ellipse':
      return `M0,${h / 2}A${w / 2},${h / 2} 0 1 0 ${w},${h / 2}A${w / 2},${h / 2} 0 1 0 0,${h / 2}Z`;
    case 'triangle':
      return `M${w / 2},0L${w},${h}L0,${h}Z`;
    case 'diamond':
      return `M${w / 2},0L${w},${h / 2}L${w / 2},${h}L0,${h / 2}Z`;
    case 'rightArrow': {
      const t = h * 0.25;
      const head = Math.min(w * 0.4, h);
      return `M0,${t}H${w - head}V0L${w},${h / 2}L${w - head},${h}V${h - t}H0Z`;
    }
    case 'leftArrow': {
      const t = h * 0.25;
      const head = Math.min(w * 0.4, h);
      return `M${w},${t}H${head}V0L0,${h / 2}L${head},${h}V${h - t}H${w}Z`;
    }
    case 'star5': {
      const pts: string[] = [];
      for (let i = 0; i < 10; i++) {
        const r = i % 2 === 0 ? 0.5 : 0.19;
        const a = (Math.PI / 5) * i - Math.PI / 2;
        pts.push(`${w / 2 + Math.cos(a) * r * w},${h / 2 + Math.sin(a) * r * h * 1.05 + h * 0.03}`);
      }
      return `M${pts.join('L')}Z`;
    }
    case 'callout': {
      const body = h * 0.78;
      return `M0,0H${w}V${body}H${w * 0.4}L${w * 0.22},${h}L${w * 0.26},${body}H0Z`;
    }
    default:
      return `M0,0H${w}V${h}H0Z`;
  }
}

const fontOf = (deck: Deck, e: SlideElement): string => e.font || deck.theme.font || DEFAULT_FONT;

// renderElement draws one element.
export function renderElement(deck: Deck, e: SlideElement): HTMLElement {
  const el = document.createElement('div');
  el.className = `sl-el sl-el-${e.type}`;
  el.dataset.id = e.id;
  placeElement(el, e);

  if (e.type === 'shape' || e.type === 'line') {
    const svg = document.createElementNS(SVG, 'svg');
    svg.setAttribute('class', 'sl-el-svg');
    svg.setAttribute('width', '100%');
    svg.setAttribute('height', '100%');
    svg.setAttribute('viewBox', `0 0 ${Math.max(e.w, 1)} ${Math.max(e.h, 1)}`);
    svg.setAttribute('preserveAspectRatio', 'none');
    svg.style.overflow = 'visible';
    const sw = e.strokeWidth || (e.type === 'line' ? 4 : 0);
    const stroke = e.stroke || (e.type === 'line' ? deck.theme.textColor || '#333333' : 'transparent');
    if (e.type === 'line') {
      const line = document.createElementNS(SVG, 'line');
      line.setAttribute('x1', '0');
      line.setAttribute('y1', String(e.h / 2));
      line.setAttribute('x2', String(e.w));
      line.setAttribute('y2', String(e.h / 2));
      line.setAttribute('stroke', stroke);
      line.setAttribute('stroke-width', String(sw));
      line.setAttribute('vector-effect', 'non-scaling-stroke');
      svg.appendChild(line);
      if (e.shape === 'arrow') {
        const head = document.createElementNS(SVG, 'path');
        const s = Math.max(sw * 3, 12);
        head.setAttribute('d', `M${e.w},${e.h / 2}L${e.w - s},${e.h / 2 - s / 2}L${e.w - s},${e.h / 2 + s / 2}Z`);
        head.setAttribute('fill', stroke);
        svg.appendChild(head);
      }
    } else {
      const path = document.createElementNS(SVG, 'path');
      path.setAttribute('d', shapePath(e.shape ?? 'rect', e.w, e.h));
      path.setAttribute('fill', e.fill || deck.theme.accent || '#4a6cf7');
      path.setAttribute('stroke', stroke);
      path.setAttribute('stroke-width', String(sw));
      path.setAttribute('vector-effect', 'non-scaling-stroke');
      svg.appendChild(path);
    }
    el.appendChild(svg);
  }
  if (e.type === 'text' || e.type === 'shape') {
    const body = document.createElement('div');
    body.className = 'sl-text';
    styleText(body, deck, e);
    const inner = document.createElement('div');
    inner.className = 'sl-text-inner';
    renderText(inner, e.text, deck.pool);
    body.appendChild(inner);
    el.appendChild(body);
  }
  if (e.type === 'image') {
    const img = document.createElement('img');
    img.className = 'sl-image';
    img.alt = e.alt ?? '';
    img.draggable = false; // the editor moves the element
    img.decoding = 'sync';
    img.dataset.asset = e.asset ?? '';
    img.addEventListener('error', () => {
      const missing = document.createElement('div');
      missing.className = 'sl-image-missing';
      missing.textContent = e.alt || t('slides.image.missing', 'Image not found');
      img.replaceWith(missing);
    });
    img.src = assetUrl(e.asset ?? '');
    el.appendChild(img);
  }
  return el;
}

// placeElement sets an element box's frame.
export function placeElement(el: HTMLElement, e: Pick<SlideElement, 'x' | 'y' | 'w' | 'h' | 'rot'>): void {
  el.style.left = `${e.x}px`;
  el.style.top = `${e.y}px`;
  el.style.width = `${e.w}px`;
  el.style.height = `${e.h}px`;
  el.style.transform = e.rot ? `rotate(${e.rot}deg)` : '';
}

export function styleText(body: HTMLElement, deck: Deck, e: SlideElement): void {
  body.style.fontFamily = fontOf(deck, e);
  body.style.fontSize = `${e.fontSize || 36}px`;
  body.style.color = e.color || deck.theme.textColor || (e.type === 'shape' ? '#ffffff' : '#1a2230');
  body.style.textAlign = e.align || (e.type === 'shape' ? 'center' : 'left');
  body.style.justifyContent = e.valign === 'top' ? 'flex-start' : e.valign === 'bottom' ? 'flex-end' : 'center';
}

// renderSlide draws a whole slide at its native size (deck width x height);
// scale it with a CSS transform.
export function renderSlide(deck: Deck, slide: Slide): HTMLElement {
  const el = document.createElement('div');
  el.className = 'sl-slide';
  el.style.width = `${deck.width}px`;
  el.style.height = `${deck.height}px`;
  el.style.background = slide.background || deck.theme.background || '#ffffff';
  for (const e of slide.elements) el.appendChild(renderElement(deck, e));
  return el;
}
