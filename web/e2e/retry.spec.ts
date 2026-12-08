import { test, expect, type Page } from '@playwright/test';

const open = async (page: Page, hash: string) => {
  await page.goto('/' + hash);
  await expect(page.locator('main')).toBeVisible();
  await page.mouse.move(640, 700); // away from the rail, which opens under a pointer
};

test.describe('Retry a blocked task from the dashboard', () => {
  test('a disconnected execution is retried from its project card', async ({ page }) => {
    await open(page, '#/projects/prj_billing');
    const card = page.getByRole('list', { name: 'Tasks' }).getByRole('listitem').filter({ hasText: 'p2-t3' });
    await card.getByRole('button', { name: /^Retry / }).click();
    const dlg = page.getByRole('dialog');
    await expect(dlg.getByRole('heading', { name: 'Retry task p2-t3?' })).toBeVisible();
    await dlg.getByRole('button', { name: 'Retry', exact: true }).click();
    await expect(dlg).toHaveCount(0);
    await expect(card.getByRole('button', { name: /^Retry / })).toHaveCount(0); // the task is Ready now
  });

  test('the Retry button sits below the title and inside the card', async ({ page }) => {
    await open(page, '#/projects/prj_billing');
    const card = page.getByRole('list', { name: 'Tasks' }).getByRole('listitem').filter({ has: page.getByText('p2-t3', { exact: true }) });
    const [c, h, b] = await Promise.all([card.boundingBox(), card.locator('h3').boundingBox(), card.getByRole('button', { name: /^Retry / }).boundingBox()]);
    expect(b!.y).toBeGreaterThanOrEqual(h!.y + h!.height - 1);
    expect(b!.y + b!.height).toBeLessThanOrEqual(c!.y + c!.height);
  });

  test('a failed execution has a Retry button and no terminal command', async ({ page }) => {
    await open(page, '#/executions');
    const card = page.getByRole('list', { name: 'Needs attention' }).getByRole('listitem').filter({ hasText: 'm3-t4' });
    await expect(card.getByText('waves task retry')).toHaveCount(0);
    await card.getByRole('button', { name: /^Retry / }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Retry', exact: true }).click();
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await expect(page.getByRole('list', { name: 'Needs attention' }).getByRole('listitem').filter({ hasText: 'm3-t4' })).toHaveCount(0);
  });

  test('the execution page offers Retry for a disconnected execution', async ({ page }) => {
    await open(page, '#/executions/exe_8f3a1c');
    await expect(page.getByRole('button', { name: /^Retry / })).toBeVisible();
    await expect(page.getByRole('link', { name: 'Open recovery' })).toBeVisible();
  });
});
