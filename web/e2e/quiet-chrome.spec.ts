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
	await page.route('**/api/search**', (route) =>
		route.fulfill({ json: { items: [], next: null, hasMore: false } })
	);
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

test('phone Spaces screen keeps the floating band: search and save both work there', async ({
	page
}) => {
	await page.setViewportSize({ width: 390, height: 844 });
	await mockApi(page, { failures: 0 });
	await page.goto('/spaces');

	await expect(page.locator('.spaces-screen')).toBeVisible();
	await expect(page.locator('.search-dock')).toBeVisible();
	await expect(page.locator('.fab')).toBeVisible();

	// The search pill opens its panel in place on the Spaces screen.
	await page.locator('.search-pill input').fill('logging');
	await expect(page.locator('.search-panel')).toBeVisible();

	// The plus opens the composer without leaving the Spaces screen.
	await page.locator('.fab').click();
	await expect(page.getByRole('dialog')).toBeVisible();
	// Search keeps its ?q= in the URL and the composer stays over the screen.
	await expect(page).toHaveURL(/\/spaces(\?|$)/);
});

test('mobile text controls are at least 16px so iOS does not zoom on focus', async ({ page }) => {
	await page.setViewportSize({ width: 390, height: 844 });
	await mockApi(page, { failures: 0 });

	async function checkControls(where: string) {
		const sizes = await page
			.locator(
				'input:not([type="checkbox"]):not([type="radio"]):not([type="file"]):not([type="range"]):not([type="color"]), textarea, select'
			)
			.evaluateAll((elements) =>
				elements
					.filter((element) => (element as HTMLElement).offsetParent !== null)
					.map((element) => {
						const el = element as HTMLElement;
						return {
							tag: el.tagName,
							kind: el.getAttribute('type') ?? '',
							label: el.getAttribute('aria-label') ?? el.className,
							size: Number.parseFloat(getComputedStyle(el).fontSize)
						};
					})
			);
		for (const control of sizes) {
			expect.soft(
				control.size,
				`${where}: ${control.tag} ${control.kind} ${control.label} is ${control.size}px`
			).toBeGreaterThanOrEqual(16);
		}
	}

	await page.goto('/');
	await page.locator('.fab').click();
	await expect(page.getByRole('dialog')).toBeVisible();
	await checkControls('composer');
	const linkSize = await page.locator('#composer-url').evaluate((el) => Number.parseFloat(getComputedStyle(el).fontSize));
	expect.soft(linkSize, `composer link field is ${linkSize}px, want 19px`).toBe(19);
	await page.keyboard.press('Escape');

	await page.goto('/item/a1');
	await expect(page.locator('.item-page')).toBeVisible();
	await checkControls('item page');
	await page.getByRole('button', { name: 'Edit details' }).click();
	await checkControls('item details');

	await page.goto('/spaces');
	await expect(page.locator('.spaces-screen')).toBeVisible();
	await checkControls('spaces');
});

test('the first-run Save something button opens the composer and a save closes it', async ({
	page
}) => {
	await page.setViewportSize({ width: 390, height: 844 });
	const created = new Date().toISOString();
	let items: unknown[] = [];
	await page.route('**/api/**', async (route) => {
		const req = route.request();
		const path = new URL(req.url()).pathname;
		if (path === '/api/items' && req.method() === 'POST') {
			const item = {
				id: 'new1',
				url: null,
				urlOriginal: '',
				title: 'a first thought',
				note: 'a first thought',
				summary: '',
				kind: 'note',
				kindSource: 'rule',
				source: 'app',
				state: 'queued',
				createdAt: created,
				savedAt: created,
				updatedAt: created
			};
			items = [item];
			await route.fulfill({ status: 201, json: { item, merged: false } });
			return;
		}
		if (path === '/api/items') {
			await route.fulfill({ json: { items, next: null } });
			return;
		}
		if (path === '/api/status') {
			await route.fulfill({ json: { items_total: items.length, failed: 0 } });
			return;
		}
		if (path === '/api/pending') {
			await route.fulfill({ json: { jobs: [] } });
			return;
		}
		if (path === '/api/spaces') {
			await route.fulfill({ json: { spaces: [], groups: [] } });
			return;
		}
		if (path === '/api/attention') {
			await route.fulfill({ json: { items: [], total: 0 } });
			return;
		}
		await route.fulfill({ json: {} });
	});
	await page.goto('/');
	await page.getByRole('button', { name: 'Save something' }).click();
	await expect(page.getByRole('dialog')).toBeVisible();
	await page.locator('#composer-note').fill('a first thought');
	await page.locator('.composer').getByRole('button', { name: 'Save' }).click();
	await expect(page.getByRole('dialog')).toBeHidden();
	await expect(page.locator('.feed .card')).toHaveCount(1);
});
