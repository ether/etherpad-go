// The chat of a presentation: a button with the number of unread messages,
// and a panel beside the slide. The messages are those of the pad's chat, so
// AI clients (MCP) read and write here too.
import '@samtv12345/etherpad-webcomponents/EpChatPanel.js';
import type { EpChatPanel } from '@samtv12345/etherpad-webcomponents';
import { t } from './strings';

export interface ChatLine {
  text: string;
  time?: number;
  userId?: string;
  userName?: string;
}

const PAGE = 50;
const idOf = (m: ChatLine): string => `${m.time}|${m.userId}|${m.text}`;

export class SlidesChat {
  readonly button = document.createElement('button');
  readonly panel = document.createElement('aside');
  private readonly view = document.createElement('ep-chat-panel') as EpChatPanel;
  private lines: ChatLine[] = [];
  private known = new Set<string>();
  private me = '';
  private oldest = 0; // index of the oldest message asked for
  private head = -1; // index of the newest message there is
  private unread = 0;
  private started = false; // the first page is there

  constructor(private send: (data: Record<string, unknown>) => void, private colorOf: (userId: string) => string | undefined) {
    this.button.type = 'button';
    this.button.className = 'sl-btn sl-chat-btn';
    this.button.hidden = true;
    this.button.addEventListener('click', () => this.toggle(!!this.panel.hidden));
    this.panel.className = 'sl-chat';
    this.panel.hidden = true;
    const v = this.view;
    v.heading = t('slides.chat', 'Chat');
    v.placeholder = t('slides.chat.placeholder', 'Write a message');
    v.sendLabel = t('slides.chat.send', 'Send');
    v.closeLabel = t('slides.chat.close', 'Close chat');
    v.emptyLabel = t('slides.chat.empty', 'No messages yet');
    v.loadingLabel = t('slides.chat.loading', 'Loading…');
    v.showClose = true;
    v.addEventListener('ep-chat-send', (ev) => {
      const text = String((ev as CustomEvent<{ text: string }>).detail.text);
      if (text.trim()) this.send({ type: 'CHAT_MESSAGE', message: { text } });
    });
    v.addEventListener('ep-chat-close', () => this.toggle(false));
    v.addEventListener('ep-chat-load-more', () => this.older());
    // The editor's keys and its clipboard are for the slide. From in here
    // they would look as if nothing was being typed.
    for (const type of ['keydown', 'copy', 'cut', 'paste']) {
      this.panel.addEventListener(type, (ev) => {
        ev.stopPropagation();
        if ((ev as KeyboardEvent).key === 'Escape') this.toggle(false);
      });
    }
    this.panel.appendChild(v);
    this.draw();
  }

  // start begins with the newest messages of a presentation.
  start(data: { userId: string; chatHead: number; showChat: boolean }): void {
    this.me = data.userId;
    this.button.hidden = !data.showChat;
    if (!data.showChat) {
      this.panel.hidden = true;
      return;
    }
    if (this.head >= 0) {
      this.catchUp();
      return;
    }
    this.head = data.chatHead;
    this.oldest = data.chatHead + 1;
    this.older();
  }

  // catchUp asks for what was written while the connection was down.
  catchUp(): void {
    if (this.button.hidden) return;
    this.send({ type: 'GET_CHAT_MESSAGES', start: this.head + 1, end: this.head + PAGE });
  }

  receive(messages: ChatLine[], live: boolean): void {
    if (!live) this.view.loading = false;
    let fresh = 0;
    const newest = this.lines[this.lines.length - 1]?.time ?? 0;
    for (const m of messages) {
      if (this.known.has(idOf(m))) continue;
      this.known.add(idOf(m));
      this.lines.push(m);
      // Not an older page, but what came while the connection was down.
      if (live || (this.started && (m.time ?? 0) >= newest)) {
        this.head++;
        if (m.userId !== this.me) fresh++;
      }
    }
    if (!live) this.started = true;
    this.lines.sort((a, b) => (a.time ?? 0) - (b.time ?? 0));
    if (this.panel.hidden) this.unread += fresh;
    this.draw();
  }

  private older(): void {
    if (this.oldest <= 0) {
      this.started = true;
      return;
    }
    const end = this.oldest - 1;
    this.oldest = Math.max(0, this.oldest - PAGE);
    this.view.loading = true;
    this.send({ type: 'GET_CHAT_MESSAGES', start: this.oldest, end });
  }

  private toggle(open: boolean): void {
    this.panel.hidden = !open;
    if (open) this.unread = 0;
    this.draw();
    if (!open) {
      this.button.focus();
      return;
    }
    void this.view.updateComplete.then(() => {
      this.view.scrollToBottom();
      this.view.focus();
    });
  }

  private draw(): void {
    this.button.textContent = this.unread > 0 ? `${t('slides.chat', 'Chat')} (${this.unread})` : t('slides.chat', 'Chat');
    this.button.setAttribute('aria-expanded', String(!this.panel.hidden));
    this.button.classList.toggle('sl-unread', this.unread > 0);
    this.view.hasMore = this.oldest > 0;
    this.view.messages = this.lines.map((m) => ({
      id: idOf(m),
      author: m.userName || t('slides.anonymous', 'Anonymous'),
      authorColor: (m.userId && this.colorOf(m.userId)) || undefined,
      time: m.time ? new Date(m.time).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) : '',
      text: m.text,
      own: m.userId === this.me,
    }));
  }
}
