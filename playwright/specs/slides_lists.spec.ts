import { test, expect, type Page } from '@playwright/test';

const open = async (page: Page, body: string): Promise<string> => {
  const id = `lists${Date.now()}${Math.floor(Math.random() * 1e6)}`;
  await page.goto(`/d/${id}`);
  await page.locator('.sl-canvas .sl-el').first().waitFor({ state: 'visible', timeout: 20000 });
  const now = await (await page.request.get(`/d/${id}/folder`)).json();
  const files = { ...now.files };
  files['slides/01-s1.md'] =
    `---\nid: s1\nelements:\n  - {id: box, type: text, x: 200, y: 200, w: 1500, h: 700, fontSize: 48}\n---\n\n<!-- box -->\n${body}\n`;
  const res = await page.request.post(`/d/${id}/folder`, { data: { base: { revision: now.revision, saved: now.saved }, files } });
  expect(res.ok()).toBe(true);
  await page.locator('.sl-canvas .sl-el[data-id="box"]').waitFor();
  return id;
};
const box = (page: Page) => page.locator('.sl-canvas .sl-el[data-id="box"]');
const stored = async (page: Page, id: string): Promise<string> => {
  await expect(page.locator('.sl-conn')).toHaveText('Saved');
  const f = await (await page.request.get(`/d/${id}/folder`)).json();
  return f.files['slides/01-s1.md'].split('<!-- box -->\n')[1].split('\n\n<!-- notes')[0];
};

test('typing in a list from Git lands where the caret is', async ({ page }) => {
  const id = await open(page, 'intro\n- one\n- two');
  await box(page).dblclick();
  await page.keyboard.press('ControlOrMeta+End');
  await page.keyboard.type('X');
  await page.keyboard.press('Backspace');
  await page.keyboard.type('!');
  expect(await stored(page, id)).toBe('intro\n- one\n- two!');
});

test('lists are shown, and made and changed with the keyboard', async ({ page }) => {
  const id = await open(page, 'plain');
  await box(page).dblclick();
  await page.keyboard.press('ControlOrMeta+End');
  await page.keyboard.press('Enter');
  await page.locator('.sl-list-bullet').click();
  await expect(page.locator('.sl-list-bullet')).toHaveAttribute('aria-pressed', 'true');
  await page.keyboard.type('one');
  await page.keyboard.press('Enter');
  await page.keyboard.type('two');
  await page.keyboard.press('Tab');
  await page.keyboard.press('Enter');
  await page.keyboard.type('three');
  await expect(box(page).locator('.sl-li')).toHaveCount(3);
  expect(await stored(page, id)).toBe('plain\n- one\n    - two\n    - three');

  // Enter in an empty item goes out a level at a time, then ends the list.
  await page.keyboard.press('Enter');
  await page.keyboard.press('Enter');
  await page.keyboard.press('Enter');
  await page.keyboard.type('after');
  expect(await stored(page, id)).toBe('plain\n- one\n    - two\n    - three\nafter');

  // Backspace at the start of an item: out of the list, then join.
  await page.keyboard.press('Home');
  await page.keyboard.press('Backspace');
  await page.keyboard.type('+');
  expect(await stored(page, id)).toBe('plain\n- one\n    - two\n    - three+after');
  await page.keyboard.press('ArrowUp');
  await page.keyboard.press('Home');
  await page.keyboard.press('Backspace');
  await page.keyboard.press('Backspace');
  await page.keyboard.type('x');
  expect(await stored(page, id)).toBe('plain\n- one\nxtwo\n    - three+after');

  // The whole box as a numbered list, and undone.
  await page.keyboard.press('Escape');
  await page.locator('.sl-list-number').click();
  await expect(box(page).locator('.sl-li')).toHaveCount(4);
  await expect(box(page).locator('.sl-li').nth(1)).toHaveAttribute('data-mark', '2.');
  expect(await stored(page, id)).toBe('1. plain\n1. one\n1. xtwo\n    1. three+after');
  await page.locator('.sl-btn[aria-label="Undo"]').click();
  expect(await stored(page, id)).toBe('plain\n- one\nxtwo\n    - three+after');
});

test('a selection over list items is replaced as seen', async ({ page }) => {
  const id = await open(page, '- one\n- two\n- three');
  await box(page).dblclick();
  await page.keyboard.press('ControlOrMeta+Home');
  await page.keyboard.press('ArrowRight');
  await page.keyboard.press('Shift+ArrowDown');
  await page.keyboard.type('X');
  expect(await stored(page, id)).toBe('- oXwo\n- three');
  await page.keyboard.press('ControlOrMeta+a');
  await page.locator('.sl-fmt-bold').click();
  expect(await stored(page, id)).toBe('- **oXwo**\n- **three**');
  await page.keyboard.press('Delete');
  await page.keyboard.type('new');
  expect(await stored(page, id)).toBe('- new');
});

test('whole lines go without touching the item below', async ({ page }) => {
  const id = await open(page, 'plain\n- one\n- two');
  await box(page).dblclick();
  await page.keyboard.press('ControlOrMeta+Home');
  await page.keyboard.press('Shift+ArrowDown');
  await page.keyboard.press('Delete');
  expect(await stored(page, id)).toBe('- one\n- two');
  await page.keyboard.press('Shift+ArrowDown');
  await page.locator('.sl-list-number').click();
  expect(await stored(page, id)).toBe('1. one\n- two');
});
