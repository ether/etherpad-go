import { test, expect, type Page, type WebSocketRoute } from '@playwright/test';

const newId = () => `tools${Date.now()}${Math.floor(Math.random() * 1e6)}`;
const open = async (page: Page, id: string): Promise<void> => {
  await page.goto(`/d/${id}`);
  await page.locator('.sl-canvas .sl-el').first().waitFor({ state: 'visible', timeout: 20000 });
};
const text = (page: Page) => page.locator('.sl-chat ep-chat-panel textarea');
const lines = (page: Page) => page.locator('.sl-chat ep-chat-message');

test('the chat reaches the others, and its keys do not reach the slide', async ({ page, browser }) => {
  const id = newId();
  await open(page, id);
  const context = await browser.newContext();
  const other = await context.newPage();
  let down = false;
  let current: WebSocketRoute | null = null;
  await other.routeWebSocket(/.*/, (ws) => {
    if (down) {
      void ws.close();
      return;
    }
    current = ws;
    ws.connectToServer();
  });
  await open(other, id);

  await page.locator('.sl-canvas .sl-el[data-id="title"]').click({ position: { x: 5, y: 5 } });
  await page.keyboard.press('Escape'); // selected, not edited
  await page.locator('.sl-chat-btn').click();
  await text(page).fill('Hello x');
  await text(page).press('End');
  await text(page).press('Backspace');
  await text(page).press('Delete');
  await text(page).press('Enter');
  await expect(lines(page)).toHaveCount(1);
  await expect(lines(page)).toContainText('Hello');
  await expect(page.locator('.sl-canvas .sl-el[data-id="title"]')).toBeVisible();

  await expect(other.locator('.sl-chat-btn')).toHaveText('Chat (1)');
  await other.locator('.sl-chat-btn').click();
  await expect(other.locator('.sl-chat-btn')).toHaveText('Chat');
  await expect(lines(other)).toHaveCount(1);
  await text(other).fill('Hi');
  await text(other).press('Enter');
  await expect(lines(page)).toHaveCount(2);

  // Written while the connection was down.
  down = true;
  await current!.close();
  await expect(other.locator('.sl-conn')).toContainText('Reconnecting');
  await text(page).fill('Still there?');
  await text(page).press('Enter');
  await expect(lines(page)).toHaveCount(3);
  await text(page).fill('Still there?');
  await text(page).press('Enter');
  await expect(lines(page)).toHaveCount(4);
  down = false;
  await expect(lines(other)).toHaveCount(4, { timeout: 30000 });

  await page.reload();
  await page.locator('.sl-chat-btn').click();
  await expect(lines(page)).toHaveCount(4);
  await context.close();
});

test('a name reaches the chat, the others and the next visit', async ({ page, browser }) => {
  const id = newId();
  await open(page, id);
  const context = await browser.newContext();
  const other = await context.newPage();
  await open(other, id);
  await page.locator('.sl-chat-btn').click();
  await text(page).fill('Who am I?');
  await text(page).press('Enter');
  await other.locator('.sl-chat-btn').click();
  await expect(lines(other)).toContainText('Anonymous');

  await page.locator('.sl-canvas .sl-el[data-id="title"]').click({ position: { x: 5, y: 5 } });
  await page.keyboard.press('Escape'); // selected, not edited
  await page.locator('.sl-name-btn').click();
  await page.locator('.sl-name').pressSequentially('Adax');
  await page.keyboard.press('Backspace');
  await page.keyboard.press('Enter');
  await expect(page.locator('.sl-name-btn')).toContainText('Ada');
  await expect(page.locator('.sl-name')).toBeHidden();
  await expect(page.locator('.sl-canvas .sl-el[data-id="title"]')).toBeVisible();
  await expect(lines(other)).toContainText('Ada'); // the message from before too

  await page.locator('.sl-name-btn').click();
  await page.locator('.sl-name').fill('Not this');
  await page.keyboard.press('Escape');
  await page.reload();
  await expect(page.locator('.sl-name-btn')).toContainText('Ada');

  await page.locator('.sl-name-btn').click();
  await page.locator('.sl-name').fill('');
  await page.keyboard.press('Enter');
  await expect(page.locator('.sl-name-btn')).toContainText('Your name');
  await expect(lines(other)).toContainText('Anonymous');
  await context.close();
});

test('a name set while the connection is slow or down is not lost', async ({ page }) => {
  let down = false;
  let hold = false;
  let current: WebSocketRoute | null = null;
  const held: (string | Buffer)[] = [];
  await page.routeWebSocket(/.*/, (ws) => {
    if (down) {
      void ws.close();
      return;
    }
    current = ws;
    const server = ws.connectToServer();
    ws.onMessage((m) => server.send(m));
    server.onMessage((m) => (hold ? held.push(m) : ws.send(m)));
  });
  await open(page, newId());
  const name = page.locator('.sl-name');
  const button = page.locator('.sl-name-btn');

  // Cancelled before the answer to the first name is there.
  hold = true;
  await button.click();
  await name.fill('Ada');
  await page.keyboard.press('Enter');
  await button.click();
  await name.fill('Not this');
  await page.keyboard.press('Escape');
  hold = false;
  for (const m of held) current!.send(m);
  await expect(button).toContainText('Ada');
  await page.reload();
  await expect(button).toContainText('Ada');

  down = true;
  await current!.close();
  await expect(page.locator('.sl-conn')).toContainText('Reconnecting');
  await button.click();
  await name.fill('Grace');
  await page.keyboard.press('Enter');
  down = false;
  await expect(button).toContainText('Grace', { timeout: 30000 });
  await page.reload();
  await expect(button).toContainText('Grace');
});

test('who may only read has no chat', async ({ page }) => {
  await page.routeWebSocket(/.*/, (ws) => {
    const server = ws.connectToServer();
    ws.onMessage((m) => server.send(m));
    server.onMessage((m) => ws.send(String(m).replace('"readonly":false', '"readonly":true')));
  });
  await open(page, newId());
  await expect(page.locator('.sl-conn')).toHaveText('Read only');
  await expect(page.locator('.sl-chat-btn')).toBeHidden();
});

test('a dragged element stops at the middle of the slide', async ({ page }) => {
  await open(page, newId());
  await page.getByRole('button', { name: 'Shape' }).click();
  await page.getByRole('menuitem', { name: 'Ellipse' }).click();
  const place = () => page.evaluate(() => {
    const sel = document.querySelector<HTMLElement>('.sl-slide-main .sl-sel')!;
    const slide = document.querySelector<HTMLElement>('.sl-slide-main')!;
    const b = sel.getBoundingClientRect();
    return { x: b.x + b.width / 2, y: b.y + b.height / 2, off: parseFloat(sel.style.left) + parseFloat(sel.style.width) / 2 - parseFloat(slide.style.width) / 2 };
  });
  await page.locator('.sl-slide-main .sl-sel').waitFor();
  const drag = async (dx: number, end = true): Promise<void> => {
    const p = await place();
    await page.mouse.move(p.x, p.y);
    await page.mouse.down();
    await page.mouse.move(p.x + dx / 2, p.y + 20, { steps: 3 });
    await page.mouse.move(p.x + dx, p.y + 40, { steps: 3 });
    if (end) await page.mouse.up();
  };
  await drag(80);
  expect(Math.abs((await place()).off)).toBeGreaterThan(20);
  await drag(-77, false);
  await expect(page.locator('.sl-guide-x')).toHaveCount(1);
  await page.mouse.up();
  await expect(page.locator('.sl-guide')).toHaveCount(0);
  expect(Math.abs((await place()).off)).toBeLessThan(0.2);
  await page.keyboard.down('Alt');
  await drag(3);
  await page.keyboard.up('Alt');
  expect(Math.abs((await place()).off)).toBeGreaterThan(1);
});

test('the theme changes all slides', async ({ page }) => {
  const id = newId();
  await page.setViewportSize({ width: 1500, height: 800 });
  await open(page, id);
  await page.getByRole('button', { name: 'Theme' }).click();
  const menu = (await page.locator('.sl-menu-list:visible').boundingBox())!;
  expect(menu.x + menu.width).toBeLessThanOrEqual(page.viewportSize()!.width);
  await page.getByLabel('Font of all slides').selectOption('Georgia');
  await page.getByLabel('Background of all slides').fill('#203040');
  await expect(page.locator('.sl-conn')).toHaveText('Saved');
  await expect(page.locator('.sl-slide-main')).toHaveCSS('background-color', 'rgb(32, 48, 64)');
  await expect(page.locator('.sl-canvas .sl-el[data-id="title"] .sl-text')).toHaveCSS('font-family', /Georgia/);
  const { files } = await (await page.request.get(`/d/${id}/folder`)).json();
  expect(files['deck.yaml']).toContain('background: "#203040"');
  expect(files['deck.yaml']).toContain('font: Georgia');
});

test.describe('in German', () => {
  test.use({ locale: 'de-DE' });
  test('the editor speaks German', async ({ page }) => {
    await page.goto(`/d/${newId()}`);
    await expect(page.getByRole('button', { name: 'Textfeld' })).toBeVisible();
    await expect(page.locator('.sl-conn')).toHaveText('Gespeichert');
    await expect(page.locator('html')).toHaveAttribute('lang', 'de');
  });
});
