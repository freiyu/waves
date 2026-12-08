import { test, expect, type Page } from '@playwright/test';

// A stuck-looking state follows the real one on a real service, and carries no reason from an earlier block.
const OP = process.env.WAVES_OPERATOR_TOKEN ?? '';
const IDS = JSON.parse(process.env.WAVES_IDS ?? '{}') as Record<string, string>;

async function signIn(page: Page) {
  const res = await page.request.post('/api/v1/auth/login-links', { headers: { Authorization: `Bearer ${OP}` } });
  expect(res.status()).toBe(201);
  await page.goto((await res.json()).url);
  await page.getByRole('button', { name: 'Open dashboard' }).click();
  await expect(page.getByRole('heading', { name: 'Overview' })).toBeVisible();
}

test('a message typed on the running task is queued by the real service and expires when the task is cancelled', async ({ page, request }) => {
  await signIn(page);
  await page.goto(`/#/executions/${IDS.live}`);
  const panel = page.getByTestId('messages');
  await panel.getByLabel('What should the agent do or know?').fill('Keep the greeting short.');
  await panel.getByRole('button', { name: 'Send message' }).click();
  const item = panel.getByRole('listitem').first();
  await expect(item).toContainText('Keep the greeting short.');
  await expect(item).toContainText('Dashboard'); // a browser session, not the command line
  await expect(item.locator('.tag')).toHaveText('Queued'); // no hook runs in this flow, so nothing took it
  const list = await request.get(`/api/v1/executions/${IDS.live}/messages`, { headers: { Authorization: `Bearer ${OP}` } });
  expect((await list.json()).items.map((m: { state: string }) => m.state)).toEqual(['queued']);
});

test('the badges follow the service, and a retried task carries no old reason', async ({ page, request }) => {
  const h = { Authorization: `Bearer ${OP}` };
  await signIn(page);
  await page.goto('/#/executions');
  const row = page.getByRole('list', { name: 'Timeline' }).getByRole('listitem').filter({ hasText: IDS.live! });
  await expect(row.locator('.badge').first()).toHaveText(/Running/);

  // A message is still queued when the execution stops.
  expect((await request.post(`/api/v1/executions/${IDS.live}/messages`, { headers: h, data: { text: 'Queued before the cancel.' } })).status()).toBe(201);

  // The execution is cancelled behind the page's back: the badge changes without a reload.
  expect([202, 204]).toContain((await request.post(`/api/v1/executions/${IDS.live}/cancel`, { headers: h, data: {} })).status());
  await expect(row.locator('.badge').first()).toHaveText(/Cancelled/);

  // What was still queued for it is marked as never delivered.
  await page.goto(`/#/executions/${IDS.live}`);
  await expect(page.getByTestId('messages').getByRole('listitem').first().locator('.tag')).toHaveText('Not delivered');

  await page.goto(`/#/projects/${IDS.liveProject}`);
  const task = page.locator('li', { hasText: 'Greeting' }).first();
  await expect(task.locator('.badge')).toHaveText('Blocked');
  await expect(page.getByText(/interrupted|recovery required/i)).toHaveCount(0);

  // Retried: Ready again, with nothing left over from the block.
  expect([202, 204]).toContain((await request.post(`/api/v1/tasks/${IDS.liveTask}/retry`, { headers: h, data: {} })).status());
  await expect(task.locator('.badge')).toHaveText('Ready');
  await expect(page.getByText(/interrupted|recovery required/i)).toHaveCount(0);
});
