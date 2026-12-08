import { test, expect, type Page } from '@playwright/test';

const PASS = 'mock-passphrase-ui-review'; // guard:allow fake fixture of the mock adapter
const open = async (page: Page, hash: string, query = '') => {
  await page.goto('/' + query + hash);
  await expect(page.locator('main')).toBeVisible();
  await page.mouse.move(640, 700); // away from the rail, which opens under a pointer
};

test.describe('LAN access in Settings', () => {
  test('it is off by default, and turning it on needs an address and the passphrase', async ({ page }) => {
    await open(page, '#/settings');
    await expect(page.getByTestId('lan-state')).toHaveText('Off');
    await expect(page.getByRole('button', { name: 'Pair phone' })).toHaveCount(0);
    await page.getByRole('button', { name: 'Turn on with passphrase' }).click();
    const dlg = page.getByRole('dialog');
    const go = dlg.getByRole('button', { name: 'Turn on', exact: true });
    await expect(go).toBeDisabled(); // no address, no passphrase
    await dlg.getByLabel('Passphrase').fill(PASS);
    await expect(go).toBeDisabled(); // still no address
    await dlg.getByLabel('Address of this computer on your network').fill('8.8.8.8');
    await go.click();
    await expect(dlg.getByText('The LAN address must be a private network address')).toBeVisible();
    await dlg.getByLabel('Address of this computer on your network').fill('192.168.1.23');
    await dlg.getByLabel('Passphrase').fill(PASS);
    await go.click();
    await expect(dlg).toHaveCount(0);
    await expect(page.getByTestId('lan-state')).toHaveText('On, not running'); // saved, not listening before the restart
    await expect(page.getByTestId('lan-host')).toHaveText('192.168.1.23');
    await expect(page.getByText('not running yet')).toBeVisible(); // a restart is still needed
    await expect(page.getByRole('button', { name: 'Pair phone' })).toBeDisabled();
  });

  test('a wrong passphrase changes nothing', async ({ page }) => {
    await open(page, '#/settings');
    await page.getByRole('button', { name: 'Turn on with passphrase' }).click();
    const dlg = page.getByRole('dialog');
    await dlg.getByLabel('Address of this computer on your network').fill('192.168.1.23');
    await dlg.getByLabel('Passphrase').fill('wrong one');
    await dlg.getByRole('button', { name: 'Turn on', exact: true }).click();
    await expect(dlg.getByText('Wrong passphrase.')).toBeVisible();
    await dlg.getByRole('button', { name: 'Cancel' }).click();
    await expect(page.getByTestId('lan-state')).toHaveText('Off');
  });

  test('turning it off signs the phones out', async ({ page }) => {
    await open(page, '#/settings', '?scenario=lan');
    const list = page.getByRole('table', { name: 'Signed-in browsers' });
    await expect(list.getByText('Safari on iPhone')).toBeVisible();
    await page.getByRole('button', { name: 'Turn off with passphrase' }).click();
    const dlg = page.getByRole('dialog');
    await expect(dlg.getByText('Browsers on this computer stay signed in.')).toBeVisible();
    await dlg.getByLabel('Passphrase').fill(PASS);
    await dlg.getByRole('button', { name: 'Turn off', exact: true }).click();
    await expect(dlg).toHaveCount(0);
    await expect(page.getByTestId('lan-state')).toHaveText('Off');
    await expect(list.getByText('Safari on iPhone')).toHaveCount(0);
    await expect(list.getByText('Chrome on Linux')).toBeVisible();
    // The listener is still up until the restart, but it refuses everything: the page says so.
    await expect(page.getByText('The network address refuses every request now')).toBeVisible();
    await expect(page.getByText(/on your network\./)).toHaveCount(0);
  });
});

test.describe('Pair phone', () => {
  test('it shows a QR code, the link and the fingerprint, and forgets them on close', async ({ page }) => {
    await open(page, '#/settings', '?scenario=lan');
    await page.getByRole('button', { name: 'Pair phone' }).click();
    const step = page.getByRole('dialog');
    await step.getByLabel('Name for this phone (optional)').fill('Pixel 8');
    await step.getByLabel('Passphrase').fill(PASS);
    await step.getByRole('button', { name: 'Make link' }).click();
    const dlg = page.getByRole('dialog', { name: 'Pair a phone' });
    await expect(dlg.getByRole('img', { name: /QR code/ })).toBeVisible();
    await expect(dlg.getByTestId('pair-fingerprint')).toContainText('5E:A1:09');
    await expect(dlg.getByText('This link has ended')).toHaveCount(0);
    await expect(dlg.getByTestId('pair-url')).toContainText('https://192.168.1.23:');
    await expect(dlg.getByText(/ends in \d+ s/)).toBeVisible();
    await expect(dlg.getByText('the certificate is not trusted')).toBeVisible();
    await dlg.getByRole('button', { name: 'Done' }).click();
    await expect(page.getByTestId('pair-url')).toHaveCount(0);
  });

  test('the link is gone from the page when its 60 seconds end', async ({ page }) => {
    await page.clock.install();
    await open(page, '#/settings', '?scenario=lan');
    await page.getByRole('button', { name: 'Pair phone' }).click();
    const step = page.getByRole('dialog');
    await step.getByLabel('Passphrase').fill(PASS);
    await step.getByRole('button', { name: 'Make link' }).click();
    const dlg = page.getByRole('dialog', { name: 'Pair a phone' });
    await expect(dlg.getByTestId('pair-url')).toBeVisible();
    await page.clock.fastForward(61_000);
    await expect(dlg.getByText('This link has ended.')).toBeVisible();
    await expect(dlg.getByTestId('pair-url')).toHaveCount(0);
    await expect(dlg.getByRole('img', { name: /QR code/ })).toHaveCount(0);
  });
});

test.describe('signed-in browsers', () => {
  test('a phone can be signed out; this browser asks first', async ({ page }) => {
    await open(page, '#/settings', '?scenario=lan');
    const list = page.getByRole('table', { name: 'Signed-in browsers' });
    await expect(list.getByText('Chrome on Linux (this one)')).toBeVisible();
    await expect(list.getByText('Over the network')).toBeVisible();
    await list.getByRole('row', { name: /Safari on iPhone/ }).getByRole('button', { name: 'Sign out' }).click();
    const dlg = page.getByRole('dialog');
    await expect(dlg.getByText('loses access at once')).toBeVisible();
    await dlg.getByRole('button', { name: 'Sign out' }).click();
    await expect(list.getByText('Safari on iPhone')).toHaveCount(0);
    await list.getByRole('button', { name: 'Sign out here' }).click();
    const own = page.getByRole('dialog');
    await expect(own.getByText('sign in again')).toBeVisible();
    await own.getByRole('button', { name: 'Sign out' }).click();
    await expect(page.getByText('Your session ended.')).toBeVisible();
  });
});

test.describe('on a phone', () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true });
  test('Settings and the pairing result fit the screen without sideways scrolling', async ({ page }) => {
    await open(page, '#/settings', '?scenario=lan');
    const wide = () => page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth);
    expect(await wide()).toBe(false);
    // The action column has no label, so its cards show no stray colon.
    const colon = await page.locator('table.cards td[data-key="act"]').first().evaluate((e) => getComputedStyle(e, '::before').content);
    expect(colon === 'none' || colon === 'normal').toBe(true);
    await page.getByRole('button', { name: 'Pair phone' }).click();
    const step = page.getByRole('dialog');
    await step.getByLabel('Passphrase').fill(PASS);
    await step.getByRole('button', { name: 'Make link' }).click();
    const dlg = page.getByRole('dialog', { name: 'Pair a phone' });
    await expect(dlg.getByTestId('pair-fingerprint')).toBeVisible();
    expect(await wide()).toBe(false);
    const box = (await dlg.boundingBox())!;
    expect(box.x).toBeGreaterThanOrEqual(0);
    expect(box.x + box.width).toBeLessThanOrEqual(390);
    // The 44 px touch target holds for the buttons of the dialog.
    // A button that was just pressed is still shrinking for a moment, so the height is polled until it settles at 44 (flaked once in six runs when measured once).
    for (const b of await dlg.getByRole('button').all()) await expect.poll(async () => (await b.boundingBox())!.height).toBeGreaterThanOrEqual(43.5);
  });
});

test.describe('Pair phone from the Overview', () => {
  test('with LAN access running, one button and the passphrase give the QR code', async ({ page }) => {
    await open(page, '#/', '?scenario=lan');
    await page.getByRole('button', { name: 'Pair phone' }).click();
    const step = page.getByRole('dialog');
    await step.getByLabel('Name for this phone (optional)').fill('Pixel 8');
    await step.getByLabel('Passphrase').fill(PASS);
    await step.getByRole('button', { name: 'Make link' }).click();
    const dlg = page.getByRole('dialog', { name: 'Pair a phone' });
    await expect(dlg.getByRole('img', { name: /QR code/ })).toBeVisible();
    await expect(dlg.getByTestId('pair-url')).toContainText('https://192.168.1.23:');
    await dlg.getByRole('button', { name: 'Done' }).click();
    await expect(page.getByTestId('pair-url')).toHaveCount(0);
  });

  test('without LAN access it says what is missing and leads to Settings', async ({ page }) => {
    await open(page, '#/');
    await page.getByRole('button', { name: 'Pair phone' }).click();
    const dlg = page.getByRole('dialog', { name: 'LAN access is not running' });
    await expect(dlg.getByText('Turn it on in Settings')).toBeVisible();
    await expect(dlg.getByLabel('Passphrase')).toHaveCount(0); // nothing is asked until there is something to pair
    await dlg.getByRole('button', { name: 'Open Settings' }).click();
    await expect(page).toHaveURL(/#\/settings$/);
    await expect(page.getByTestId('lan-state')).toHaveText('Off');
  });

  test('a wrong passphrase makes no link', async ({ page }) => {
    await open(page, '#/', '?scenario=lan');
    await page.getByRole('button', { name: 'Pair phone' }).click();
    const step = page.getByRole('dialog');
    await step.getByLabel('Passphrase').fill('wrong one');
    await step.getByRole('button', { name: 'Make link' }).click();
    await expect(step.getByText('Wrong passphrase.')).toBeVisible();
    await expect(page.getByTestId('pair-url')).toHaveCount(0);
  });
});
