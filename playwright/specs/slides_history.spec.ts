import { test, expect } from '@playwright/test';

test('an earlier version is shown and restored', async ({ page }) => {
  const id = `history${Date.now()}${Math.floor(Math.random() * 1e6)}`;
  await page.goto(`/d/${id}`);
  const title = page.locator('.sl-canvas .sl-el[data-id="title"]');
  await title.waitFor({ state: 'visible', timeout: 20000 });
  await title.click();
  await page.keyboard.type('Keep me');
  await page.keyboard.press('Escape');
  await page.locator('.sl-add-slide').click();
  await expect(page.locator('.sl-conn')).toHaveText('Saved');

  await page.locator('.sl-history-btn').click();
  const versions = page.locator('.sl-history-version');
  await expect(versions).toHaveCount(2); // what was done just now, and the start
  await expect(versions.first()).toContainText('Current version');
  await expect(page.locator('.sl-history-slide')).toHaveCount(2);
  await expect(page.locator('.sl-history-slide').first()).toContainText('Keep me');
  await expect(page.locator('.sl-history-restore')).toBeHidden();

  await versions.last().click();
  await expect(page.locator('.sl-history-slide')).toHaveCount(1);
  await expect(page.locator('.sl-history-slide')).not.toContainText('Keep me');
  // Keys are not for the slide below.
  await page.keyboard.press('Delete');
  await page.locator('.sl-history-restore').click();
  await expect(page.locator('.sl-history')).toHaveCount(0);
  await expect(page.locator('.sl-thumb')).toHaveCount(1);
  await expect(title).toHaveText('');

  // Undone by restoring what was there before: nothing is lost.
  const res = await page.request.get(`/d/${id}/history`);
  const { revisions } = await res.json();
  expect(revisions.length).toBeGreaterThan(3);
  await page.locator('.sl-history-btn').click();
  await expect(versions).toHaveCount(2);
  await page.keyboard.press('Escape');
  await expect(page.locator('.sl-history')).toHaveCount(0);
  await expect(page.locator('.sl-thumb')).toHaveCount(1);
});
