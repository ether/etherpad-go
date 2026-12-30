// The chat of a presentation: a button with the number of unread messages,
// and a panel beside the slide. The messages are those of the pad's chat, so
// AI clients (MCP) read and write here too.
import '@samtv12345/etherpad-webcomponents/EpChatPanel.js';
import type { EpChatPanel } from '@samtv12345/etherpad-webcomponents';
import { ChatLog, type ChatLine, type Range } from './chatLog';
import { t } from './strings';

export class SlidesChat {
  readonly button = document.createElement('button');
  readonly panel = document.createElement('aside');
  private readonly view = document.createElement('ep-chat-panel') as EpChatPanel;
  private log: ChatLog | null = null;
  private asked: Range | null = null; // the older page that is on its way
  private me = '';
  private unread = 0;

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

  // start begins with the newest messages of a presentation. Who may only
  // read has no chat, as in the pads.
  start(data: { userId: string; chatHead: number; showChat: boolean; readonly: boolean }): void {
    this.me = data.userId;
    this.button.hidden = !data.showChat || data.readonly;
    if (this.button.hidden) {
      this.panel.hidden = true;
      return;
    }
    if (this.log) {
      this.catchUp();
      return;
    }
    this.log = new ChatLog(data.chatHead);
    this.older();
    this.draw();
  }

  // catchUp asks for what was written while the connection was down, and
  // again for an older page whose answer got lost with it.
  catchUp(): void {
    if (this.button.hidden || !this.log) return;
    if (this.asked) this.ask(this.asked);
    this.ask(this.log.newer());
  }

  receive(messages: ChatLine[], live: boolean): void {
    if (!this.log || this.button.hidden) return;
    const { fresh, again } = this.log.add(messages, live);
    if (again) this.ask(this.log.newer());
    const older = this.asked;
    if (!live && older && (messages.length === 0 || messages.some((m) => m.num !== undefined && m.num <= older.end))) {
      this.asked = null;
      this.view.loading = false;
    }
    if (this.panel.hidden) this.unread += fresh.filter((m) => m.userId !== this.me).length;
    this.draw();
  }

  // named shows someone's messages under their new name.
  named(userId: string, name: string): void {
    this.log?.rename(userId, name);
    this.draw();
  }

  private ask(r: Range): void {
    this.send({ type: 'GET_CHAT_MESSAGES', ...r });
  }

  private older(): void {
    if (this.asked) return;
    this.asked = this.log?.older() ?? null;
    if (!this.asked) return;
    this.view.loading = true;
    this.ask(this.asked);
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
    this.view.hasMore = this.log?.hasMore ?? false;
    this.view.messages = (this.log?.lines() ?? []).map((m, i) => ({
      id: m.num === undefined ? `system-${i}` : String(m.num),
      author: m.userName || t('slides.anonymous', 'Anonymous'),
      authorColor: (m.userId && this.colorOf(m.userId)) || undefined,
      time: m.time ? new Date(m.time).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) : '',
      text: m.text,
      own: m.userId === this.me,
    }));
  }
}
