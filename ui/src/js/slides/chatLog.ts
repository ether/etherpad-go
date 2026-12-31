// The chat messages a client has, by their number in the pad's chat. The
// numbers come from the server: time, author and text are not unique.
export interface ChatLine {
  text: string;
  num?: number; // missing on system messages, which are not stored
  time?: number;
  userId?: string;
  userName?: string;
}

export interface Range {
  start: number;
  end: number;
}

export const PAGE = 50;

export class ChatLog {
  private byNum = new Map<number, ChatLine>();
  private system: ChatLine[] = [];
  private oldest = 0; // everything from here on was asked for
  private synced = -1; // everything up to here is there, or older than oldest

  constructor(private readonly head = -1) {
    this.oldest = head + 1;
    this.synced = head;
  }

  get hasMore(): boolean {
    return this.oldest > 0;
  }

  // older is the page before the ones asked for so far.
  older(): Range | null {
    if (!this.hasMore) return null;
    const end = this.oldest - 1;
    this.oldest = Math.max(0, this.oldest - PAGE);
    return { start: this.oldest, end };
  }

  // newer is what may have been missed.
  newer(): Range {
    return { start: this.synced + 1, end: this.synced + PAGE };
  }

  // add takes messages and returns those that are new since the chat was
  // opened, and whether there may be more to ask newer() for.
  add(messages: ChatLine[], live: boolean): { fresh: ChatLine[]; again: boolean } {
    const fresh: ChatLine[] = [];
    let last = this.synced;
    for (const m of messages) {
      if (m.num === undefined) {
        this.system.push(m);
        fresh.push(m);
        continue;
      }
      last = Math.max(last, m.num);
      if (this.byNum.has(m.num)) continue;
      this.byNum.set(m.num, m);
      if (m.num > this.head) fresh.push(m);
    }
    // A live message can come before the page with those ahead of it.
    const again = !live && last > this.synced;
    if (!live || last === this.synced + 1) this.synced = last;
    return { fresh, again };
  }

  rename(userId: string, userName: string): void {
    for (const m of this.byNum.values()) if (m.userId === userId) m.userName = userName;
  }

  lines(): ChatLine[] {
    return [...this.byNum.values(), ...this.system].sort((a, b) => (a.time ?? 0) - (b.time ?? 0) || (a.num ?? Infinity) - (b.num ?? Infinity) || 0);
  }
}
