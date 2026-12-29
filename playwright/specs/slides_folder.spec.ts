import { test, expect } from '@playwright/test';

// The folder for Git (etherpad-go slides pull/push) talks to these routes.
test('a pushed folder shows at once, next to what is being typed', async ({ page }) => {
  const id = `folder${Date.now()}${Math.floor(Math.random() * 1e6)}`;
  await page.goto(`/d/${id}`);
  const title = page.locator('.sl-canvas .sl-el[data-id="title"]');
  await title.waitFor({ state: 'visible', timeout: 20000 });
  await title.click();
  await page.keyboard.type('Numbers');
  await expect(page.locator('.sl-conn')).toHaveText('Saved');

  const pulled = await (await page.request.get(`/d/${id}/folder`)).json();
  expect(pulled.files['slides/01-s1.md']).toContain('<!-- title -->\n# Numbers\n');

  await page.keyboard.type(' of 2026');
  await expect(page.locator('.sl-conn')).toHaveText('Saved');
  const files = { ...pulled.files };
  files['slides/01-s1.md'] = files['slides/01-s1.md'].replace('# Numbers', '# The **Numbers**');
  files['slides/02-new.md'] = '---\nid: new\nlayout: blank\n---\n';
  files['deck.yaml'] += '  - new\n';
  const base = { revision: pulled.revision, saved: pulled.saved };
  const pushed = await (await page.request.post(`/d/${id}/folder`, { data: { base, files } })).json();
  expect(pushed.changes).toBe(2);

  await expect(title).toHaveText('The Numbers of 2026');
  await expect(page.locator('.sl-thumb')).toHaveCount(2);
  await page.keyboard.type('!'); // still editing, the caret where it was
  await expect(title).toHaveText('The Numbers of 2026!');
  await expect(page.locator('.sl-conn')).toHaveText('Saved');
  const now = await (await page.request.get(`/d/${id}/folder`)).json();
  expect(now.files['slides/01-s1.md']).toContain('# The **Numbers** of 2026!\n');
});
