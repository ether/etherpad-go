import { test, expect, type Page } from '@playwright/test';

const newId = (): string => `img${Date.now()}${Math.floor(Math.random() * 1e6)}`;
const open = async (page: Page, id: string): Promise<void> => {
  await page.goto(`/d/${id}`);
  await page.locator('.sl-slide-main').waitFor({ state: 'visible', timeout: 20000 });
};
const images = (page: Page) => page.locator('.sl-canvas .sl-image');
// loaded: the browser has the picture, and it is this wide.
const width = (page: Page, n = 0): Promise<number> => images(page).nth(n).evaluate((i: HTMLImageElement) => (i.complete ? i.naturalWidth : -1));
// draw makes a picture in the page, in a format of the browser's.
const draw = async (page: Page, w: number, h: number, type: string, color: string): Promise<Buffer> =>
  Buffer.from(
    await page.evaluate(
      ([w, h, type, color]) => {
        const c = document.createElement('canvas');
        c.width = w as number;
        c.height = h as number;
        const g = c.getContext('2d')!;
        g.fillStyle = color as string;
        g.fillRect(0, 0, c.width, c.height);
        return c.toDataURL(type as string).split(',')[1];
      },
      [w, h, type, color] as const,
    ),
    'base64',
  );
const choose = (page: Page, name: string, mimeType: string, buffer: Buffer) =>
  page.getByLabel('Image files').setInputFiles({ name, mimeType, buffer });
const box = (page: Page) =>
  page.locator('.sl-canvas .sl-el-image').first().evaluate((e: HTMLElement) => [parseFloat(e.style.width), parseFloat(e.style.height)]);

test.describe('Images in presentations', () => {
  test('are added, described, seen by others, kept and exported', async ({ page, browser }) => {
    const id = newId();
    await open(page, id);
    const other = await (await browser.newContext()).newPage();
    await open(other, id);

    await choose(page, 'photo.png', 'image/png', await draw(page, 300, 150, 'image/png', '#00aa55'));
    await expect.poll(() => width(page)).toBe(300);
    await expect.poll(() => width(other)).toBe(300);

    await page.getByLabel('Image description').fill('A green field');
    await page.locator('.sl-stage').click({ position: { x: 5, y: 5 } }); // elsewhere, without Enter
    await page.locator('.sl-canvas').click({ position: { x: 5, y: 5 } });
    await expect(images(other)).toHaveAttribute('alt', 'A green field');
    await expect(page.getByLabel('Image description')).toBeHidden();

    // Another format than PowerPoint knows is turned into one it does.
    await choose(page, 'drawing.svg', 'image/svg+xml', Buffer.from('<svg xmlns="http://www.w3.org/2000/svg" width="80" height="40"><rect width="80" height="40" fill="red"/></svg>'));
    await expect.poll(() => width(other, 1)).toBe(80);

    await expect(page.locator('.sl-conn')).toHaveText('Saved');
    await page.reload();
    await expect.poll(() => width(page)).toBe(300);
    await expect(page.locator('.sl-thumb .sl-image')).toHaveCount(2);
    const file = (await (await page.request.get(`/d/${id}/export.pptx`)).body()).toString('latin1');
    expect(file).toContain('ppt/media/image1.png');
    expect(file).toContain('ppt/media/image2.png');
    await other.context().close();
  });

  test('do not tell where a photo was taken', async ({ page }) => {
    const id = newId();
    await open(page, id);
    const jpeg = await draw(page, 90, 60, 'image/jpeg', '#446688');
    const segment = (marker: number, data: Buffer): Buffer =>
      Buffer.concat([Buffer.from([0xff, marker, (data.length + 2) >> 8, (data.length + 2) & 255]), data]);
    // The camera data comes after something long.
    const photo = Buffer.concat([
      jpeg.subarray(0, 2), segment(0xec, Buffer.alloc(65000)), segment(0xec, Buffer.alloc(65000)),
      segment(0xe1, Buffer.from('Exif\0\0MM\0*\0\0\0\x08\0\0SECRETPLACE', 'latin1')), jpeg.subarray(2),
    ]);
    const stored = page.waitForResponse((r) => r.url().endsWith(`/${id}/assets`) && r.request().method() === 'POST');
    await choose(page, 'photo.jpg', 'image/jpeg', photo);
    const { hash } = await (await stored).json();
    await expect.poll(() => width(page)).toBe(90);
    const kept = await (await page.request.get(`/d/${id}/assets/${hash}`)).body();
    expect(kept.length).toBeGreaterThan(100);
    expect(kept.toString('latin1')).not.toContain('SECRETPLACE');
  });

  test('can be pasted and dropped; what is no image is refused', async ({ page }) => {
    await open(page, newId());
    const png = (await draw(page, 60, 60, 'image/png', '#3366ff')).toString('base64');
    const send = (kind: 'paste' | 'drop') =>
      page.evaluate(
        ([kind, png]) => {
          const data = new DataTransfer();
          data.items.add(new File([Uint8Array.from(atob(png), (c) => c.charCodeAt(0))], 'x.png', { type: 'image/png' }));
          if (kind === 'paste') {
            const ev = new ClipboardEvent('paste', { bubbles: true, cancelable: true });
            // Firefox leaves files out of the clipboard data of made-up events.
            Object.defineProperty(ev, 'clipboardData', { value: data });
            document.body.dispatchEvent(ev);
          } else {
            const r = document.querySelector('.sl-canvas')!.getBoundingClientRect();
            const at = { clientX: r.left + r.width / 4, clientY: r.top + r.height / 4, bubbles: true, cancelable: true, dataTransfer: data };
            document.querySelector('.sl-canvas')!.dispatchEvent(new DragEvent('drop', at));
          }
        },
        [kind, png] as const,
      );
    await send('paste');
    await expect(images(page)).toHaveCount(1);
    await send('drop');
    await expect(images(page)).toHaveCount(2);
    // Dropped where the pointer was: its middle is at a quarter of the slide.
    const at = await page.locator('.sl-canvas .sl-el-image').nth(1).evaluate((e: HTMLElement) => [parseFloat(e.style.left) + 30, parseFloat(e.style.top) + 30]);
    expect(Math.abs(at[0] - 480)).toBeLessThan(3);
    expect(Math.abs(at[1] - 270)).toBeLessThan(3);

    await choose(page, 'broken.png', 'image/png', Buffer.from('not a picture'));
    await expect(page.locator('.sl-flash')).toContainText('cannot read');
    await expect(images(page)).toHaveCount(2);
  });

  test('keep their proportions when a corner is dragged; copies are pasted and undone', async ({ page }) => {
    await open(page, newId());
    await choose(page, 'wide.jpg', 'image/jpeg', await draw(page, 400, 200, 'image/jpeg', '#884400'));
    await expect.poll(() => width(page)).toBe(400);
    const corner = (await page.locator('.sl-h-se').boundingBox())!;
    await page.mouse.move(corner.x + 4, corner.y + 4);
    await page.mouse.down();
    await page.mouse.move(corner.x + 90, corner.y + 10, { steps: 4 });
    await page.mouse.up();
    const [w, h] = await box(page);
    expect(w).toBeGreaterThan(450);
    expect(w / h).toBeCloseTo(2, 1);

    await page.keyboard.press('ControlOrMeta+c');
    await page.keyboard.press('ControlOrMeta+v');
    await expect(images(page)).toHaveCount(2);
    await page.keyboard.press('ControlOrMeta+z');
    await expect(images(page)).toHaveCount(1);
  });
});
