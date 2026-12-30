import { describe, expect, it } from 'vitest';
import { ChatLog, PAGE, type ChatLine, type Range } from './chatLog';

const all: ChatLine[] = Array.from({ length: 200 }, (_, num) => ({ num, text: 'same', time: 5, userId: 'a' }));
const page = (r: Range, head: number): ChatLine[] => all.slice(r.start, Math.min(r.end, head) + 1);
const nums = (log: ChatLog): (number | undefined)[] => log.lines().map((m) => m.num);

describe('ChatLog', () => {
  it('keeps equal messages apart and takes each only once', () => {
    const log = new ChatLog(-1);
    expect(log.add([all[0], all[1]], true).fresh).toHaveLength(2);
    expect(log.add([all[1]], true).fresh).toHaveLength(0);
    expect(nums(log)).toEqual([0, 1]);
  });

  it('older pages are not new, whatever their time is', () => {
    const log = new ChatLog(79);
    expect(log.add(page(log.older()!, 79), false)).toEqual({ fresh: [], again: false });
    expect(log.add(page(log.older()!, 79), false)).toEqual({ fresh: [], again: false });
    expect(log.older()).toBeNull();
    expect(nums(log)).toHaveLength(80);
    expect(log.newer().start).toBe(80);
  });

  it('catches up over several pages, with live messages in between', () => {
    const log = new ChatLog(-1); // empty when it was opened
    let r = log.newer();
    log.add([all[130]], true); // written after the reconnect, here first
    let rounds = 0;
    for (;;) {
      rounds++;
      if (!log.add(page(r, 130), false).again) break;
      r = log.newer();
    }
    expect(rounds).toBe(Math.ceil(131 / PAGE) + 1);
    expect(nums(log)).toEqual(all.slice(0, 131).map((m) => m.num));
    expect(log.newer().start).toBe(131);
  });

  it('a live message after a gap does not hide the gap', () => {
    const log = new ChatLog(3);
    log.add([all[7]], true);
    expect(log.newer().start).toBe(4);
  });
});
