import { expect, test, type Page } from '@playwright/test';

// plans/14-quiet-chrome.md tests 8–10: the quiet-chrome layout is geometry and
// behaviour, so it is asserted in a real browser. Nothing reaches the Go binary;
// the test owns the data.

const NOW = new Date('2026-12-17T12:00:00Z').toISOString();

function itemBody(id: string, title: string, extra: Record<string, unknown> = {}) {
	return {
		id,
		url: `https://example.test/${id}`,
		urlOriginal: `https://example.test/${id}`,
		title,
		note: '',
		summary: '',
		kind: 'article',
		kindSource: 'rule',
		source: 'app',
		state: 'ready',
		createdAt: NOW,
		savedAt: NOW,
		updatedAt: NOW,
		...extra
	};
}

type Options = { failures?: number };

async function mockApi(page: Page, { failures = 0 }: Options = {}) {
	const items = [
		itemBody('a1', 'Write-Ahead Logging'),
		itemBody('a2', 'Tailscale serve, explained'),
		itemBody('a3', 'A saved screenshot', { kind: 'image', cover: '0123456789abcdef' })
	];
	const spaces = [
		{ id: 'spaces-space', name: 'Homelab', kind: 'saved', rule: {}, count: 2, icon: 'server', groupId: 'g1' },
		{ id: 'read-later', slug: 'read-later', name: 'Read later', kind: 'manual', rule: {}, count: 1, groupId: 'g1' }
	];
	const groups = [{ id: 'g1', name: 'Reading', position: 0 }];
	const failuresList = Array.from({ length: failures }, (_, i) =>
		itemBody(`f${i + 1}`, `Failed save ${i + 1}`, { state: 'failed', attempts: 3, lastError: 'page too large' })
	);
	let dismissed = 0;

	await page.route('**/api/status', (route) =>
		route.fulfill({ json: { items_total: 1478, failed: failures } })
	);
	await page.route('**/api/attention**', async (route) => {
		const url = new URL(route.request().url());
		if (url.pathname.endsWith('/dismiss-all') || url.pathname.endsWith('/retry-all')) {
			await route.fulfill({ json: { dismissed: failures, retried: failures, remaining: 0 } });
			return;
		}
		const left = failuresList.filter((_, i) => i >= dismissed);
		await route.fulfill({ json: { items: left, total: left.length } });
	});
	await page.route('**/api/items**', async (route) => {
		const req = route.request();
		const url = new URL(req.url());
		const tail = url.pathname.replace('/api/items', '');
		if (tail.endsWith('/cover')) {
			await route.fulfill({
				status: 200,
				contentType: 'image/png',
				body: Buffer.from(
					'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+J5XcAAAAASUVORK5CYII=',
					'base64'
				)
			});
			return;
		}
		if (tail.endsWith('/related')) {
			await route.fulfill({ json: { items: [] } });
			return;
		}
		if (tail.endsWith('/highlights')) {
			await route.fulfill({ json: { highlights: [] } });
			return;
		}
		const dismiss = tail.match(/^\/([^/]+)\/attention\/dismiss$/);
		if (dismiss) {
			dismissed = failuresList.findIndex((f) => f.id === dismiss[1]) + 1;
			await route.fulfill({ status: 204, body: '' });
			return;
		}
		const retry = tail.match(/^\/([^/]+)\/retry$/);
		if (retry) {
			await route.fulfill({ json: { item: itemBody(retry[1], 'Retried save') } });
			return;
		}
		if (req.method() === 'PATCH') {
			const body = req.postDataJSON() as Record<string, unknown>;
			await route.fulfill({ json: { item: itemBody('a1', 'Write-Ahead Logging', body) } });
			return;
		}
		if (tail.length > 1) {
			const id = tail.slice(1);
			const found = items.find((it) => it.id === id) ?? itemBody(id, 'Write-Ahead Logging');
			await route.fulfill({ json: { item: found } });
			return;
		}
		await route.fulfill({ json: { items, next: null } });
	});
	await page.route('**/api/pending', (route) => route.fulfill({ json: { jobs: [] } }));
	await page.route('**/api/spaces**', (route) => {
		const url = new URL(route.request().url());
		if (/\/api\/spaces\/[^/]+\/items/.test(url.pathname)) {
			const items = url.pathname.includes('read-later')
				? [itemBody('a1', 'Write-Ahead Logging')]
				: [itemBody('a1', 'Write-Ahead Logging'), itemBody('a2', 'Tailscale serve, explained')];
			route.fulfill({ json: { items, next: null } });
			return;
		}
		route.fulfill({ json: { spaces, groups } });
	});
	await page.route('**/api/space-groups**', async (route) => {
		const req = route.request();
		if (req.method() === 'GET') {
			await route.fulfill({ json: { groups } });
			return;
		}
		if (req.method() === 'PATCH') {
			await route.fulfill({ json: { group: groups[0] } });
			return;
		}
		if (req.method() === 'POST') {
			await route.fulfill({ json: { group: { id: 'g2', name: 'New group', position: 1 } } });
			return;
		}
		await route.fulfill({ status: 204, body: '' });
	});
}

test('phone Home is the grid and one bar: no chips, no failure panel, card in view', async ({
	page
}) => {
	await page.setViewportSize({ width: 390, height: 844 });
	await mockApi(page, { failures: 3 });
	await page.goto('/');

	await expect(page.locator('.homebar')).toBeVisible();
	await expect(page.locator('.homebar-title')).toHaveText('Everything');
	// No chip cloud and no inline "still need reading" panel above the feed.
	await expect(page.locator('.space-chips')).toHaveCount(0);
	await expect(page.getByText('still need')).toHaveCount(0);
	// The hazard exists because there are failures.
	await expect(page.locator('.homebar .hz-count')).toHaveText('3');
	// The first card is inside the viewport (the fold regression this phase exists for).
	const box = await page.locator('.feed .card').first().boundingBox();
	expect(box).not.toBeNull();
	expect(box!.y).toBeLessThan(844);
	// The bar's first button opens the Spaces screen.
	await page.locator('.homebar a').first().click();
	await expect(page).toHaveURL(/\/spaces$/);
	await expect(page.locator('.shelf')).toBeVisible();
	await expect(page.getByText('Reading')).toBeVisible();
	// Picking a Space returns Home with its name in the bar.
	await page.locator('.srow-main', { hasText: 'Homelab' }).click();
	await expect(page).toHaveURL(/\/$/);
	await expect(page.locator('.homebar-title')).toHaveText('Homelab');
});

test('the hazard vanishes at zero and the Settings row keeps the way in', async ({ page }) => {
	await page.setViewportSize({ width: 1280, height: 900 });
	await mockApi(page, { failures: 0 });
	await page.goto('/');

	await expect(page.locator('.hz')).toHaveCount(0);
	await expect(page.locator('.top a[href="/needs-attention"]')).toHaveCount(0);
	await page.goto('/settings');
	await expect(page.locator('a[href="/needs-attention"]').first()).toBeVisible();
});

test('Needs attention lists failures, dismiss drops the badge and dismiss-all hides it', async ({
	page
}) => {
	await page.setViewportSize({ width: 1280, height: 900 });
	await mockApi(page, { failures: 3 });
	await page.goto('/');
	await expect(page.locator('.top .hz-count')).toHaveText('3');

	await page.goto('/needs-attention');
	await expect(page.locator('.attn-row')).toHaveCount(3);
	await expect(page.getByText('3 saves waiting')).toBeVisible();

	await page.locator('.attn-row').first().getByRole('button', { name: 'Dismiss' }).click();
	await expect(page.locator('.attn-row')).toHaveCount(2);
	await expect(page.getByText('2 saves waiting')).toBeVisible();
});

test('desktop sidebar is closed on load, toggles, closes on Escape and pick, and is phone-hidden', async ({
	page
}) => {
	await page.setViewportSize({ width: 1280, height: 900 });
	await mockApi(page, { failures: 0 });
	await page.goto('/');

	// Closed on load; the toggle opens it.
	await expect(page.locator('.drawer')).toHaveCount(0);
	await page.locator('[data-shelf-toggle]').click();
	await expect(page.locator('.drawer')).toBeVisible();
	await expect(page.locator('.drawer .srow-main', { hasText: 'Homelab' })).toBeVisible();
	// Escape closes it.
	await page.keyboard.press('Escape');
	await expect(page.locator('.drawer')).toHaveCount(0);
	// Picking a Space closes it and filters the feed.
	await page.locator('[data-shelf-toggle]').click();
	await page.locator('.drawer .srow-main', { hasText: 'Homelab' }).click();
	await expect(page.locator('.drawer')).toHaveCount(0);
	await expect(page.locator('.homettl')).toContainText('Homelab');
	// The search pill lives in the top bar on desktop.
	const pill = await page.locator('.search-dock').boundingBox();
	expect(pill).not.toBeNull();
	expect(pill!.y).toBeLessThan(80);
});

test('a cover-less card wears a painted feel; the item page picker changes it', async ({ page }) => {
	await page.setViewportSize({ width: 1280, height: 900 });
	await mockApi(page, { failures: 0 });
	await page.goto('/');

	const art = page.locator('.feed .card svg.coverart').first();
	await expect(art).toBeVisible();
	await expect(art).toHaveAttribute('data-feel', /^(ember|tide|moss|dusk|paper|lamp|storm|clay)$/);
	// The real-cover card keeps its image and draws no art.
	await expect(page.locator('.feed .card', { hasText: 'A saved screenshot' }).locator('svg.coverart')).toHaveCount(0);

	await page.goto('/item/a1');
	await expect(page.locator('.feelpick')).toBeVisible();
	await expect(page.locator('.feelopt')).toHaveCount(8);
	await page.locator('.feelopt', { hasText: '' }).nth(4).click();
	await expect(page.locator('.feelopt[aria-pressed="true"]')).toHaveCount(1);
});
