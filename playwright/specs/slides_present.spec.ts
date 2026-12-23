import { test, expect, type Page } from '@playwright/test';

const newId = (): string => `show${Date.now()}${Math.floor(Math.random() * 1e6)}`;
const open = async (page: Page, id: string): Promise<void> => {
  await page.goto(`/d/${id}`);
  await page.locator('.sl-slide-main').waitFor({ state: 'visible', timeout: 20000 });
};
const title = (page: Page) => page.locator('.sl-canvas .sl-el[data-id="title"]');
const write = async (page: Page, text: string): Promise<void> => {
  await title(page).click();
  await page.keyboard.type(text);
  await page.keyboard.press('Escape');
};
// Three slides: One, Two, Three; the first with notes.
const deck = async (page: Page): Promise<string> => {
  const id = newId();
  await open(page, id);
  await write(page, 'One');
  await page.locator('.sl-notes').fill('Say hello');
  for (const name of ['Two', 'Three']) {
    await page.getByRole('button', { name: '+ New slide' }).click();
    await write(page, name);
  }
  await expect(page.locator('.sl-conn')).toHaveText('Saved');
  return id;
};
const present = async (page: Page, how: string): Promise<void> => {
  await page.getByRole('button', { name: 'Present ▾' }).click();
  await page.getByRole('menuitem', { name: how }).click();
};
const shown = (page: Page) => page.locator('.sl-show-stage');

test.describe('Presenting', () => {
  test('goes through the slides, leaves hidden ones out and shows edits live', async ({ page, browser }) => {
    const id = await deck(page);
    const other = await (await browser.newContext()).newPage();
    await open(other, id);

    await page.locator('.sl-thumb').nth(1).hover();
    await page.locator('.sl-thumb').nth(1).getByRole('button', { name: 'Hide slide when presenting' }).click();
    await present(page, 'From the beginning');
    await expect(shown(page)).toHaveText('One');
    await expect(page.locator('.sl-show-count')).toHaveText('1 / 2');
    await page.keyboard.press('ArrowRight');
    await expect(shown(page)).toHaveText('Three');

    // Someone corrects the slide that is on the screen.
    await other.locator('.sl-thumb').nth(2).click();
    await title(other).click();
    await title(other).click();
    await other.keyboard.press('ControlOrMeta+a');
    await other.keyboard.type('Third');
    await expect(shown(page)).toHaveText('Third');

    await page.keyboard.press(' ');
    await expect(shown(page)).toHaveText('End of the presentation');
    await page.keyboard.press('ArrowLeft');
    await expect(shown(page)).toHaveText('Third');
    await shown(page).click({ position: { x: 10, y: 200 } }); // the left edge goes back
    await expect(shown(page)).toHaveText('One');
    await shown(page).click({ position: { x: 600, y: 200 } });
    await expect(shown(page)).toHaveText('Third');
    await page.getByRole('button', { name: /End the presentation/ }).click();
    await expect(page.locator('.sl-show')).toHaveCount(0);
    await expect(page.locator('.sl-count')).toHaveText('Slide 3 of 3'); // where the show was

    // The shortcut presents also with a box selected.
    await title(page).click();
    await page.keyboard.press('Escape');
    await page.keyboard.press('Control+Enter');
    await expect(shown(page)).toHaveText('Third');
    await page.keyboard.press('Escape');
    await expect(page.locator('.sl-show')).toHaveCount(0);
    await other.context().close();
  });

  test('the presenter view shows notes and the next slide, and controls the show', async ({ page }) => {
    await deck(page);
    await page.locator('.sl-thumb').first().click();
    const popup = page.waitForEvent('popup');
    await present(page, 'With presenter view');
    const speaker = await popup;
    await expect(speaker.locator('.sl-speaker-now')).toHaveText('One');
    await expect(speaker.locator('.sl-speaker-next')).toHaveText('Two');
    await expect(speaker.locator('.sl-speaker-notes')).toHaveText('Say hello');
    await expect(speaker.locator('.sl-speaker-time')).toHaveText(/^\d\d:\d\d$/);
    await speaker.getByRole('button', { name: 'Next slide' }).click();
    await expect(shown(page)).toHaveText('Two');
    await speaker.keyboard.press('ArrowRight');
    await expect(shown(page)).toHaveText('Three');
    await expect(speaker.locator('.sl-speaker-next')).toHaveText('Last slide');
    const closed = speaker.waitForEvent('close');
    await page.getByRole('button', { name: /End the presentation/ }).click();
    await closed;
  });

  test('is downloaded as a PowerPoint file', async ({ page }) => {
    const id = await deck(page);
    const waiting = page.waitForEvent('download');
    await page.getByRole('link', { name: 'Download .pptx' }).click();
    expect((await waiting).suggestedFilename()).toBe(`${id}.pptx`);
    const res = await page.request.get(`/d/${id}/export.pptx`);
    expect(res.headers()['content-type']).toContain('presentationml.presentation');
    expect((await res.body()).subarray(0, 2).toString()).toBe('PK');
    // Reading neither creates a presentation nor turns a text pad into one.
    expect((await page.request.get(`/d/${newId()}/export.pptx`)).status()).toBe(404);
  });
});
