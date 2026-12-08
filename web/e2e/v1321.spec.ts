import { test, expect, type Page } from '@playwright/test';

const PASS = 'mock-passphrase-ui-review'; // guard:allow fake fixture of the mock adapter

const open = async (page: Page, hash: string) => {
  await page.goto('/' + hash);
  await expect(page.locator('main')).toBeVisible();
  await page.mouse.move(640, 700); // away from the rail, which opens under a pointer
};

test.describe('A note on approving a phase', () => {
  test('the note of an approval waits for the agent and shows on the project, saying what is true', async ({ page }) => {
    await open(page, '#/projects/prj_docs/review');
    await page.getByLabel(/Override reason/).fill('Known front matter issue.');
    await page.getByLabel(/Note for the agent/).fill('Keep the front matter fix small in P2.');
    await page.getByLabel('Approval passphrase').fill(PASS);
    await page.getByRole('button', { name: 'Approve phase' }).click();
    await expect(page.getByText('This phase review was')).toBeVisible();
    const nav = page.getByRole('navigation', { name: 'Project pages' });
    await nav.getByRole('link', { name: /^Overview/ }).click();
    const panel = page.getByTestId('phase-notes');
    await expect(panel).toContainText('Keep the front matter fix small in P2.');
    await expect(panel.locator('.tag').first()).toHaveText('Queued');
    await expect(panel).toContainText('An idle agent is not woken');
  });

  test('an approval without a note leaves no panel', async ({ page }) => {
    await open(page, '#/projects/prj_docs/review');
    await page.getByLabel(/Override reason/).fill('Known front matter issue.');
    await page.getByLabel('Approval passphrase').fill(PASS);
    await page.getByRole('button', { name: 'Approve phase' }).click();
    await expect(page.getByText('This phase review was')).toBeVisible();
    await page.getByRole('navigation', { name: 'Project pages' }).getByRole('link', { name: /^Overview/ }).click();
    await expect(page.getByRole('heading', { name: 'Requirements' })).toBeVisible();
    await expect(page.getByTestId('phase-notes')).toHaveCount(0);
  });

  test('a note that is too long or holds hidden characters cannot be sent, and says why', async ({ page }) => {
    await open(page, '#/projects/prj_docs/review');
    await page.getByLabel(/Override reason/).fill('Known front matter issue.');
    await page.getByLabel('Approval passphrase').fill(PASS);
    const approve = page.getByRole('button', { name: 'Approve phase' });
    const note = page.getByLabel(/Note for the agent/);
    await expect(approve).toBeEnabled();
    await note.fill('x'.repeat(2001));
    await expect(approve).toBeDisabled();
    await expect(page.getByRole('alert').filter({ hasText: '1 character too long' })).toBeVisible();
    await note.fill('a​b');
    await expect(approve).toBeDisabled();
    await expect(page.getByRole('alert').filter({ hasText: 'hidden characters' })).toBeVisible();
    await note.fill('x'.repeat(2000));
    await expect(approve).toBeEnabled();
  });

  test('a rejection takes its own feedback field and stores no note', async ({ page }) => {
    await open(page, '#/projects/prj_docs/review');
    await page.getByLabel(/What must change/).fill('The build still fails.');
    await page.getByLabel('Approval passphrase').fill(PASS);
    await page.getByRole('button', { name: 'Reject', exact: true }).click();
    await expect(page.getByText('This phase review was')).toBeVisible();
    await page.getByRole('navigation', { name: 'Project pages' }).getByRole('link', { name: /^Overview/ }).click();
    await expect(page.getByTestId('phase-notes')).toHaveCount(0);
  });
});
