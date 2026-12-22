import {expect, test, type Page} from "@playwright/test";
import {clearPadContent, goToNewPad, goToPad, undoChanges, writeToPad} from "../helper/padHelper";

// Most emoji take two units in JavaScript and count as one character on the
// server. A pad with one has to keep working like any other.

const lines = (page: Page): Promise<string[]> => page.locator('#innerdocbody > div').allTextContents();
const exported = async (page: Page, padId: string): Promise<string> =>
    (await page.request.get(`/p/${padId}/export/txt`)).text();

test.describe('emoji in a pad', () => {
    test('is stored, with everything typed after it', async ({page}) => {
        const padId = await goToNewPad(page);
        await clearPadContent(page);
        await writeToPad(page, 'a😀b');
        await expect.poll(() => exported(page, padId)).toBe('a😀b\n');
        await writeToPad(page, 'cd 👨‍👩‍👧');
        await page.keyboard.press('Enter');
        await writeToPad(page, '🎀 second line');
        await expect.poll(() => exported(page, padId)).toBe('a😀bcd 👨‍👩‍👧\n🎀 second line\n');

        // The attributes stay on their characters: bold only the last word.
        for (let i = 0; i < 4; i++) await page.keyboard.press('Shift+ArrowLeft');
        await page.keyboard.press('Control+b');
        await expect(page.locator('#innerdocbody b')).toHaveText('line');

        await page.waitForTimeout(1500);
        await page.reload();
        await expect.poll(() => lines(page), {timeout: 20000}).toEqual(['a😀bcd 👨‍👩‍👧', '🎀 second line']);
        await expect(page.locator('#innerdocbody b')).toHaveText('line');
    });

    test('replacing it by a similar one and undoing that', async ({page}) => {
        const padId = await goToNewPad(page);
        await clearPadContent(page);
        await writeToPad(page, 'x😀y');
        await expect.poll(() => exported(page, padId)).toBe('x😀y\n');
        await page.keyboard.press('ArrowLeft');
        await page.keyboard.press('Shift+ArrowLeft');
        await page.keyboard.type('😁'); // shares its first half with 😀
        await expect.poll(() => exported(page, padId)).toBe('x😁y\n');
        await undoChanges(page);
        await expect.poll(() => exported(page, padId)).not.toContain('😁');
        await writeToPad(page, '!');
        await expect.poll(() => exported(page, padId)).toContain('!');
        await expect.poll(async () => `${(await lines(page)).join('\n')}\n` === await exported(page, padId)).toBe(true);
    });

    test('two people write around emoji at the same time', async ({page, browser}) => {
        const padId = await goToNewPad(page);
        await clearPadContent(page);
        await writeToPad(page, '😀😀😀');
        const other = await (await browser.newContext()).newPage();
        await goToPad(other, padId);
        await expect.poll(() => lines(other), {timeout: 20000}).toEqual(['😀😀😀']);
        await other.locator('#innerdocbody > div').first().click();
        for (let i = 0; i < 4; i++) await other.keyboard.press('ArrowLeft');
        await Promise.all([
            page.keyboard.type(' end 🎀 of it', {delay: 60}),
            other.keyboard.type('start 🐀 of it ', {delay: 60}),
        ]);
        const want = 'start 🐀 of it 😀😀😀 end 🎀 of it';
        await expect.poll(() => lines(page), {timeout: 15000}).toEqual([want]);
        await expect.poll(() => lines(other), {timeout: 15000}).toEqual([want]);
        expect(await exported(page, padId)).toBe(`${want}\n`);
        await other.context().close();
    });

    test('the timeslider goes through the revisions', async ({page}) => {
        const padId = await goToNewPad(page);
        await clearPadContent(page);
        for (const part of ['one 😀', ' two 🎀', ' three']) {
            await writeToPad(page, part);
            await page.waitForTimeout(1200);
        }
        await expect.poll(() => exported(page, padId)).toBe('one 😀 two 🎀 three\n');
        await page.goto(`/p/${padId}/timeslider`);
        const text = page.locator('#innerdocbody');
        await expect(text).toHaveText('one 😀 two 🎀 three', {timeout: 20000});
        const seen = new Set<string>();
        for (let i = 0; i < 40; i++) {
            const button = page.locator('#leftstep');
            if (await button.count() === 0) break;
            await button.click();
            await page.waitForTimeout(120);
            seen.add((await text.textContent()) ?? '');
        }
        expect([...seen].join('|')).toContain('one 😀 two 🎀|');
        expect([...seen].every((t) => !/[\uE000-\uF8FF\uFFFD]/.test(t))).toBe(true);
    });
});
