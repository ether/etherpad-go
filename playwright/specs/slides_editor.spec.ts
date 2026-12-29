import { test, expect, type Page, type WebSocketRoute } from '@playwright/test';

const open = async (page: Page, id: string): Promise<void> => {
  await page.goto(`/d/${id}`);
  await page.locator('.sl-slide-main').waitFor({ state: 'visible', timeout: 20000 });
};
const newId = (): string => `deck${Date.now()}${Math.floor(Math.random() * 1e6)}`;
const element = (page: Page, id: string) => page.locator(`.sl-canvas .sl-el[data-id="${id}"]`);
const textOf = (page: Page, id: string) => element(page, id).locator('.sl-text-inner');
const lines = (page: Page, id: string): Promise<string[]> => element(page, id).locator('.sl-line').allTextContents();
const saved = (page: Page) => expect(page.locator('.sl-conn')).toHaveText('Saved');

test.describe('Presentation editor', () => {
  test('the start page opens a new presentation', async ({ page }) => {
    await page.goto('/');
    await page.locator('#newSlides').click();
    await page.waitForURL(/\/d\/.+/);
    await expect(page.locator('.sl-slide-main')).toBeVisible();
    await expect(page.locator('.sl-thumb')).toHaveCount(1);
  });

  test('text is typed in place, formatted, and still there after a reload', async ({ page }) => {
    const id = newId();
    await open(page, id);
    await element(page, 'title').click();
    await expect(textOf(page, 'title')).toBeFocused();
    await page.keyboard.type('Hello 😀 world');
    await page.keyboard.press('Enter');
    await page.keyboard.type('second');
    await page.keyboard.press('Enter');
    await page.keyboard.press('Enter');
    await page.keyboard.type('fourth');
    expect(await lines(page, 'title')).toEqual(['Hello 😀 world', 'second', '', 'fourth']);
    await page.keyboard.press('Backspace');
    for (let i = 0; i < 5; i++) await page.keyboard.press('Shift+ArrowLeft'); // Shift+Home does not select on macOS
    await page.keyboard.press('Control+b');
    await expect(textOf(page, 'title').locator('span', { hasText: 'fourt' })).toHaveCSS('font-weight', '700');
    await expect(page.getByRole('button', { name: 'Bold' })).toHaveAttribute('aria-pressed', 'true');
    // Joining lines: the caret is at the start of the last one.
    await page.keyboard.press('ArrowLeft');
    await page.keyboard.press('Backspace');
    await page.keyboard.press('Backspace');
    expect(await lines(page, 'title')).toEqual(['Hello 😀 world', 'secondfourt']);
    await page.keyboard.press('Escape');
    await expect(textOf(page, 'title')).not.toBeFocused();
    await saved(page);
    await page.reload();
    await expect.poll(() => lines(page, 'title')).toEqual(['Hello 😀 world', 'secondfourt']);
    await expect(textOf(page, 'title').locator('span', { hasText: 'fourt' })).toHaveCSS('font-weight', '700');
  });

  test('text from an input method lands at the caret, and typing goes on after it', async ({ page, browserName }) => {
    test.skip(browserName !== 'chromium', 'composes through the DevTools protocol; Firefox does for the emoji above');
    await open(page, newId());
    await element(page, 'title').click();
    await page.keyboard.type('ab');
    await page.keyboard.press('ArrowLeft');
    const cdp = await page.context().newCDPSession(page);
    for (const text of ['に', 'にほ', 'にほん']) await cdp.send('Input.imeSetComposition', { text, selectionStart: text.length, selectionEnd: text.length });
    await cdp.send('Input.insertText', { text: '日本' });
    await page.keyboard.type('!');
    expect(await lines(page, 'title')).toEqual(['a日本!b']);
    await saved(page);
    await page.reload();
    await expect.poll(() => lines(page, 'title')).toEqual(['a日本!b']);
  });

  test('two people type in the same box, each keeping their caret', async ({ page, browser }) => {
    const id = newId();
    await open(page, id);
    const other = await (await browser.newContext()).newPage();
    await open(other, id);
    await element(page, 'title').click();
    await page.keyboard.type('middle');
    await expect(textOf(other, 'title')).toHaveText('middle');
    // Bob now types in front of Alice, who goes on typing at the end.
    await element(other, 'title').click();
    await element(other, 'title').click();
    await expect(textOf(other, 'title')).toBeFocused();
    for (let i = 0; i < 6; i++) await other.keyboard.press('ArrowLeft');
    await Promise.all([other.keyboard.type('start ', { delay: 25 }), page.keyboard.type(' end', { delay: 30 })]);
    await expect(textOf(page, 'title')).toHaveText('start middle end');
    await expect(textOf(other, 'title')).toHaveText('start middle end');
    await expect(textOf(page, 'title')).toBeFocused();
    await expect(page.locator('.sl-remote-name')).toBeVisible();
    // Undo takes back Alice's typing only.
    await page.keyboard.press('Control+z');
    await expect(textOf(other, 'title')).toHaveText(/^start\s*(middle)?\s*$/);
    await expect(textOf(other, 'title')).toContainText('start');
    await page.keyboard.press('Control+Shift+z');
    await expect(textOf(other, 'title')).toHaveText('start middle end');
    // Who joins later sees where the others are, until they leave.
    const third = await (await browser.newContext()).newPage();
    await open(third, id);
    await expect(third.locator('.sl-dot')).toHaveCount(2);
    await other.context().close();
    await expect(third.locator('.sl-dot')).toHaveCount(1);
    await third.context().close();
  });

  test('shapes are added, moved, resized, rotated, undone and seen by others', async ({ page, browser }) => {
    const id = newId();
    await open(page, id);
    const other = await (await browser.newContext()).newPage();
    await open(other, id);
    await page.getByRole('button', { name: 'Shape ▾' }).click();
    await page.getByRole('menuitem', { name: 'Ellipse' }).click();
    const shape = page.locator('.sl-canvas .sl-el-shape');
    await expect(other.locator('.sl-canvas .sl-el-shape')).toHaveCount(1);
    const style = (p: Page) => p.locator('.sl-canvas .sl-el-shape').evaluate((e: HTMLElement) => [e.style.left, e.style.width, e.style.transform].join('|'));
    const first = await style(page);

    const drag = async (from: { x: number; y: number }, dx: number, dy: number): Promise<void> => {
      await page.mouse.move(from.x, from.y);
      await page.mouse.down();
      await page.mouse.move(from.x + dx / 2, from.y + dy / 2);
      await page.mouse.move(from.x + dx, from.y + dy);
      await page.mouse.up();
    };
    const mid = async (sel: string) => {
      // In one step: boundingBox() may look at an element that a redraw
      // has just replaced.
      return page.locator(sel).first().waitFor().then(() => page.evaluate((s) => {
        const b = document.querySelector(s)!.getBoundingClientRect();
        return { x: b.x + b.width / 2, y: b.y + b.height / 2 };
      }, sel));
    };
    await drag(await mid('.sl-canvas .sl-el-shape'), 60, 30);
    const moved = await style(page);
    expect(moved).not.toBe(first);
    await drag(await mid('.sl-h-e'), 40, 0);
    const wide = await style(page);
    expect(wide.split('|')[1]).not.toBe(moved.split('|')[1]);
    expect(wide.split('|')[0]).toBe(moved.split('|')[0]); // the left side stays
    await drag(await mid('.sl-rot'), 60, 60);
    const turned = await style(page);
    expect(turned).toContain('rotate(');
    await expect.poll(() => style(other)).toBe(turned);

    for (const want of [wide, moved, first]) {
      await page.keyboard.press('Control+z');
      await expect.poll(() => style(page)).toBe(want);
    }
    await page.keyboard.press('Delete');
    await expect(shape).toHaveCount(0);
    await expect(other.locator('.sl-canvas .sl-el-shape')).toHaveCount(0);
    await page.keyboard.press('Control+z');
    await expect(other.locator('.sl-canvas .sl-el-shape')).toHaveCount(1);
    // A double click writes into the shape.
    await shape.dblclick();
    await page.keyboard.type('inside');
    await expect(other.locator('.sl-canvas .sl-el-shape .sl-text-inner')).toHaveText('inside');
    await other.context().close();
  });

  test('slides are added, reordered, duplicated and deleted; notes are kept', async ({ page }) => {
    const id = newId();
    await open(page, id);
    await page.locator('.sl-notes').fill('Say hello first');
    await page.getByRole('button', { name: '+ New slide' }).click();
    await expect(page.locator('.sl-thumb')).toHaveCount(2);
    await expect(page.locator('.sl-notes')).toHaveValue('');
    await element(page, 'title').click();
    await page.keyboard.type('Second');
    await page.locator('.sl-thumb').nth(1).dragTo(page.locator('.sl-thumb').nth(0), { targetPosition: { x: 60, y: 5 } });
    await expect(page.locator('.sl-thumb').nth(0)).toContainText('Second');
    await page.locator('.sl-thumb').nth(0).hover();
    await page.locator('.sl-thumb').nth(0).getByRole('button', { name: 'Duplicate slide' }).click();
    await expect(page.locator('.sl-thumb')).toHaveCount(3);
    await page.locator('.sl-thumb').nth(1).hover();
    await page.locator('.sl-thumb').nth(1).getByRole('button', { name: 'Delete slide' }).click();
    await expect(page.locator('.sl-thumb')).toHaveCount(2);
    await saved(page);
    await page.reload();
    await expect(page.locator('.sl-thumb')).toHaveCount(2);
    await page.locator('.sl-thumb').nth(1).click();
    await expect(page.locator('.sl-notes')).toHaveValue('Say hello first');
  });

  test('edits made while the connection is down arrive afterwards', async ({ page, browser }) => {
    const id = newId();
    let down = false;
    let current: WebSocketRoute | null = null;
    await page.routeWebSocket(/.*/, (ws) => {
      if (down) {
        void ws.close();
        return;
      }
      current = ws;
      ws.connectToServer();
    });
    await open(page, id);
    const other = await (await browser.newContext()).newPage();
    await open(other, id);
    await element(page, 'title').click();
    await page.keyboard.type('on');
    await expect(textOf(other, 'title')).toHaveText('on');
    down = true;
    await current!.close();
    await expect(page.locator('.sl-conn')).toContainText('Reconnecting');
    await page.keyboard.type(' off');
    await element(other, 'subtitle').click();
    await other.keyboard.type('meanwhile');
    down = false;
    await expect(textOf(other, 'title')).toHaveText('on off', { timeout: 30000 });
    await expect(textOf(page, 'subtitle')).toHaveText('meanwhile', { timeout: 30000 });
    await other.context().close();
  });

  test('a text pad is not opened as a presentation', async ({ page }) => {
    const id = newId();
    await page.goto(`/p/${id}`);
    await page.waitForTimeout(3000);
    await page.goto(`/d/${id}`);
    await expect(page.locator('.sl-wrong')).toBeVisible();
    await expect(page.locator('.sl-wrong a')).toHaveAttribute('href', new RegExp(`/p/${id}$`));
  });
});
