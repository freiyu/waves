import { test, expect, type Page } from '@playwright/test';

const open = async (page: Page, hash: string) => {
  await page.goto('/' + hash);
  await expect(page.locator('main')).toBeVisible();
  await page.mouse.move(640, 700); // away from the rail, which opens under a pointer
};
const panel = (page: Page) => page.getByTestId('messages');

test.describe('Messages to a running task', () => {
  test('a message is queued, then delivered, then confirmed, and says only what is true', async ({ page }) => {
    await open(page, '#/executions/exe_a07e52');
    const box = panel(page).getByLabel('What should the agent do or know?');
    await box.fill('Use the existing retry helper.');
    await panel(page).getByRole('button', { name: 'Send message' }).click();
    const item = panel(page).getByRole('list', { name: 'Messages sent to this execution' }).getByRole('listitem').first();
    await expect(item).toContainText('Use the existing retry helper.');
    await expect(item).toContainText('Dashboard');
    await expect(box).toHaveValue('');
    await expect(item.locator('.tag')).toHaveText('Delivered, not confirmed');
    await expect(item.locator('.tag')).toHaveText('Confirmed by the agent');
    await expect(panel(page)).toContainText('A message is not an approval');
  });

  test('Ctrl+Enter sends, an empty or too long text cannot be sent', async ({ page }) => {
    await open(page, '#/executions/exe_a07e52');
    const send = panel(page).getByRole('button', { name: 'Send message' });
    const box = panel(page).getByLabel('What should the agent do or know?');
    await expect(send).toBeDisabled();
    await box.fill('x'.repeat(2001));
    await expect(send).toBeDisabled();
    await expect(panel(page)).toContainText('1 character too many');
    await box.fill('short one');
    await expect(panel(page)).toContainText('1991 characters left');
    await box.press('Control+Enter');
    await expect(panel(page).getByRole('listitem').first()).toContainText('short one');
  });

  test('an idle agent is told it will not be woken, and the message stays queued', async ({ page }) => {
    await open(page, '#/executions/exe_f9a1c4');
    await expect(panel(page)).toContainText('does not wake it');
    await panel(page).getByLabel('What should the agent do or know?').fill('Continue with the refund rules.');
    await panel(page).getByRole('button', { name: 'Send message' }).click();
    const item = panel(page).getByRole('listitem').first();
    await expect(item.locator('.tag')).toHaveText('Queued');
    await page.waitForTimeout(2500);
    await expect(item.locator('.tag')).toHaveText('Queued');
  });

  test('a connection without the message hook says so, and a disconnected agent is named', async ({ page }) => {
    await open(page, '#/executions/exe_8f3a1c');
    await expect(panel(page)).toContainText('no hook that carries messages');
    await expect(panel(page)).toContainText('disconnected');
  });

  test('an ended execution with no message shows no panel; one that had messages lists them and takes no more', async ({ page }) => {
    await open(page, '#/executions/exe_b220f1');
    await expect(panel(page)).toHaveCount(0);
    await open(page, '#/executions/exe_f9a1c4');
    await panel(page).getByLabel('What should the agent do or know?').fill('Before it stops.');
    await panel(page).getByRole('button', { name: 'Send message' }).click();
    await expect(panel(page).getByRole('listitem')).toHaveCount(1);
    await page.getByRole('button', { name: 'Interrupt' }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Interrupt' }).click();
    await expect(panel(page)).toContainText('has ended');
    await expect(panel(page).getByRole('textbox')).toHaveCount(0);
    await expect(panel(page).getByRole('listitem').first().locator('.tag')).toHaveText('Not delivered');
    await expect(panel(page).getByRole('listitem').first()).toContainText('The execution ended first.');
  });

  test('a message stays listed when the panel is opened again', async ({ page }) => {
    await open(page, '#/executions/exe_f9a1c4');
    await panel(page).getByLabel('What should the agent do or know?').fill('First.');
    await panel(page).getByRole('button', { name: 'Send message' }).click();
    await expect(panel(page).getByRole('listitem')).toHaveCount(1);
    await page.getByRole('link', { name: 'Executions', exact: true }).first().click();
    await open(page, '#/executions/exe_f9a1c4');
    await expect(panel(page).getByRole('listitem')).toHaveCount(1);
  });

  test('only the latest message shows; older ones open on request', async ({ page }) => {
    await open(page, '#/executions/exe_f9a1c4');
    const box = panel(page).getByLabel('What should the agent do or know?');
    for (const t of ['one', 'two', 'three']) {
      await box.fill(t);
      await panel(page).getByRole('button', { name: 'Send message' }).click();
      await expect(box).toHaveValue('');
    }
    const items = panel(page).getByRole('list', { name: 'Messages sent to this execution' }).getByRole('listitem');
    await expect(items).toHaveCount(1);
    await expect(items.first()).toContainText('three');
    await panel(page).getByRole('button', { name: 'Show 2 earlier' }).click();
    await expect(items).toHaveCount(3);
    await expect(items.first()).toContainText('one');
  });

  test('on a phone the box and the Send button fit the screen and keep their size', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 800 });
    await open(page, '#/executions/exe_a07e52');
    const box = panel(page).getByLabel('What should the agent do or know?');
    await box.fill('From my phone.');
    const send = panel(page).getByRole('button', { name: 'Send message' });
    const [b, s] = await Promise.all([box.boundingBox(), send.boundingBox()]);
    expect(b!.x).toBeGreaterThanOrEqual(0);
    expect(b!.x + b!.width).toBeLessThanOrEqual(390);
    expect(s!.x + s!.width).toBeLessThanOrEqual(390);
    expect(s!.height).toBeGreaterThanOrEqual(43.5);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
    await send.click();
    await expect(panel(page).getByRole('listitem').first()).toContainText('From my phone.');
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  });

  test('a hidden character is explained before sending, and Send stays off', async ({ page }) => {
    await open(page, '#/executions/exe_a07e52');
    const box = panel(page).getByLabel('What should the agent do or know?');
    await box.fill('plain\u200Bzero');
    await expect(panel(page).getByRole('alert')).toContainText('hidden characters');
    await expect(panel(page).getByText('plain\\u{200B}zero', { exact: true })).toBeVisible(); // the echo is outside the live alert
    await expect(panel(page).getByRole('button', { name: 'Send message' })).toBeDisabled();
    await box.fill('plain zero');
    await expect(panel(page).getByRole('alert')).toHaveCount(0);
    await expect(panel(page).getByRole('button', { name: 'Send message' })).toBeEnabled();
  });

  test('a list that does not load says so instead of looking empty', async ({ page }) => {
    await page.goto('/?scenario=nomessages#/executions/exe_a07e52');
    await expect(panel(page).getByRole('alert')).toContainText('The message list did not load');
    await expect(panel(page)).not.toContainText('Nothing sent yet');
  });

  test('a message with surrounding blank lines is trimmed, and Ctrl+Enter is announced on the box', async ({ page }) => {
    await open(page, '#/executions/exe_a07e52');
    const box = panel(page).getByLabel('What should the agent do or know?');
    await expect(box).toHaveAttribute('aria-keyshortcuts', /Control\+Enter/);
    await box.fill('\n  trimmed text  \n');
    await box.press('Control+Enter');
    await expect(panel(page).getByRole('listitem').first()).toHaveText(/trimmed text/);
    await expect(panel(page).getByRole('status').filter({ hasText: 'Message queued.' })).toHaveCount(1);
  });
});
