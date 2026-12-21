/* eslint-disable-next-line max-len */
// @license magnet:?xt=urn:btih:8e4f440f4c65981c5bf93c76d35135ba5064d8b7&dn=apache-2.0.txt Apache-2.0
/**
 * Copyright 2011 Peter Martischka, Primary Technology.
 * Copyright 2020 Richard Hansen
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */


import { listRecent } from './recentDocs';
import {codeFromLocation, createTransfer, isValidTransferId, redeemTransfer, transferLink} from './tokenTransfer';

const randomPadName = () => {
  // the number of distinct chars (64) is chosen to ensure that the selection will be uniform when
  // using the PRNG below
  const chars = '0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz-_';
  // the length of the pad name is chosen to get 120-bit security: log2(64^20) = 120
  const stringLength = 20;
  // make room for 8-bit integer values that span from 0 to 255.
  const randomarray = new Uint8Array(stringLength);
  // use browser's PRNG to generate a "unique" sequence
  crypto.getRandomValues(randomarray);
  let randomstring = '';
  for (let i = 0; i < stringLength; i++) {
    // instead of writing "Math.floor(randomarray[i]/256*64)"
    // we can save some cycles.
    const rnum = Math.floor(randomarray[i] / 4);
    randomstring += chars.substring(rnum, rnum + 1);
  }
  return randomstring;
};

const byId = <T extends HTMLElement>(id: string): T => {
  const element = document.getElementById(id);
  if (element == null) {
    throw new Error(`Element #${id} not found`);
  }
  return element as T;
};

const lang = (): string => {
  const c = document.cookie.match(/(?:^|; )language=([^;]+)/)?.[1];
  if (c) {
    try {
      Intl.getCanonicalLocales(c); // throws on invalid tags — fall through
      return c;
    } catch { /* invalid cookie value */ }
  }
  return navigator.language;
};

// Greeting + date line for the launcher header. The three greeting variants
// come server-translated as data attributes on the <h1>.
const renderHeader = (): void => {
  const greeting = byId<HTMLHeadingElement>('greeting');
  const hour = new Date().getHours();
  const key = hour < 11 ? 'morning' : hour < 18 ? 'day' : 'evening';
  greeting.textContent = greeting.dataset[key] ?? '';
  byId('dateline').textContent = new Intl.DateTimeFormat(lang(), {
    weekday: 'long', day: 'numeric', month: 'long',
  }).format(new Date());
};

const relTime = (ts: number): string => {
  const mins = Math.round((ts - Date.now()) / 60000);
  const rtf = new Intl.RelativeTimeFormat(lang(), { numeric: 'auto' });
  if (mins > -60) return rtf.format(mins, 'minute');
  if (mins > -60 * 24) return rtf.format(Math.round(mins / 60), 'hour');
  return rtf.format(Math.round(mins / (60 * 24)), 'day');
};

const renderRecent = (): void => {
  const docs = listRecent().slice(0, 5);
  if (docs.length === 0) return; // section stays hidden
  const section = byId('recentSection');
  const list = byId('recentList');
  for (const doc of docs) {
    const a = document.createElement('a');
    a.className = 'recent-item';
    a.href = `${doc.type}/${encodeURIComponent(doc.name)}`;
    const dot = document.createElement('span');
    dot.className = doc.type === 's' ? 'recent-dot sheet' : doc.type === 'd' ? 'recent-dot slides' : 'recent-dot';
    const name = document.createElement('span');
    name.className = 'recent-name';
    name.textContent = doc.name;
    const time = document.createElement('span');
    time.className = 'recent-time';
    time.textContent = relTime(doc.ts);
    a.append(dot, name, time);
    list.appendChild(a);
  }
  section.hidden = false;
};

// Session transfer: "send" creates a code for another browser, "receive"
// redeems one. A transfer link (?transfer=<code>) opens the section with the
// code filled in; redeeming still needs a click, so a link alone never
// replaces a session.
const initTransfer = (): void => {
  const section = document.getElementById('transferSection') as HTMLDetailsElement | null;
  if (section == null) return;
  const fetchFn = (url: string, init?: RequestInit) => fetch(url, {credentials: 'same-origin', ...init});
  const storage = window.localStorage;

  const nowButton = byId<HTMLButtonElement>('transferNow');
  const result = byId('transferResult');
  const codeOut = byId<HTMLInputElement>('transferCode');
  const copyButton = byId<HTMLButtonElement>('copyTransferLink');
  const sendError = byId('transferError');
  let link = '';

  nowButton.addEventListener('click', async () => {
    nowButton.disabled = true;
    sendError.hidden = true;
    const id = await createTransfer(fetchFn, storage);
    nowButton.disabled = false;
    if (id == null) {
      result.hidden = true;
      sendError.hidden = false;
      return;
    }
    link = transferLink(document.baseURI, id);
    codeOut.value = id;
    copyButton.disabled = false;
    result.hidden = false;
  });
  codeOut.addEventListener('focus', () => codeOut.select());
  copyButton.addEventListener('click', async () => {
    try {
      await navigator.clipboard.writeText(link);
      copyButton.textContent = '✓';
      copyButton.disabled = true;
    } catch {
      codeOut.value = link;
      codeOut.select();
    }
  });

  const form = byId<HTMLFormElement>('receiveForm');
  const input = byId<HTMLInputElement>('codeInput');
  const receiveButton = byId<HTMLButtonElement>('receiveButton');
  const receiveError = byId('receiveError');
  let pending = false;
  const sync = () => { receiveButton.disabled = pending || !isValidTransferId(input.value); };
  input.addEventListener('input', () => { receiveError.hidden = true; sync(); });
  form.addEventListener('submit', async (event) => {
    event.preventDefault();
    if (pending) return;
    pending = true;
    receiveError.hidden = true;
    sync();
    if (await redeemTransfer(input.value, fetchFn, storage)) {
      // Drop ?transfer= so a reload does not try the spent code again.
      const u = new URL(window.location.href);
      u.searchParams.delete('transfer');
      window.location.replace(u.toString());
      return;
    }
    pending = false;
    sync();
    receiveError.hidden = false;
  });

  const code = codeFromLocation(window.location.href);
  if (code != null) {
    input.value = code;
    section.open = true;
    sync();
    receiveButton.focus();
  }
};

const initWelcomeScreen = (): void => {
  const goToNameForm = byId<HTMLFormElement>('go2Name');
  const padNameInput = byId<HTMLInputElement>('padname');
  const randomButton = byId<HTMLButtonElement>('newPad');

  goToNameForm.addEventListener('submit', (event) => {
    event.preventDefault();
    const padname = padNameInput.value.trim();
    if (padname.length > 0) {
      window.location.href = `p/${encodeURIComponent(padname)}`;
      return;
    }
    alert('Please enter a name');
  });

  randomButton.addEventListener('click', () => {
    window.location.href = `p/${randomPadName()}`;
  });

  const newSheetButton = byId<HTMLButtonElement>('newSheet');
  newSheetButton.addEventListener('click', () => {
    window.location.href = `s/${randomPadName()}`;
  });

  const newSlidesButton = byId<HTMLButtonElement>('newSlides');
  newSlidesButton.addEventListener('click', () => {
    window.location.href = `d/${randomPadName()}`;
  });

  renderHeader();
  renderRecent();
  initTransfer();

  // start the custom js
  if (typeof window.customStart === 'function') window.customStart();
};

if (document.readyState === 'loading') {
  document.addEventListener('DOMContentLoaded', initWelcomeScreen, {once: true});
} else {
  initWelcomeScreen();
}

// @license-end
