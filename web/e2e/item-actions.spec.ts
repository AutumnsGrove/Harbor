import { expect, test, type Page, type Route } from '@playwright/test';

// plans/17: item-page force actions and adding pictures, mocked at the API.
const NOW = new Date('2026-12-18T12:00:00Z').toISOString();
const PNG = Buffer.from(
	'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+J5XcAAAAASUVORK5CYII=',
	'base64'
);
const SHA = 'a'.repeat(64);

function itemBody(id: string, extra: Record<string, unknown> = {}) {
	return {
		id,
		url: 'https://example.test/thin',
		urlOriginal: 'https://example.test/thin',
		title: 'A thin save',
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

function mediaBody() {
	return {
		id: 'm1',
		kind: 'image',
		filename: 'shot.png',
		contentType: 'image/png',
		bytes: PNG.length,
		sha256: SHA,
		width: 32,
		height: 24,
		url: `/api/media/${SHA}`,
		thumbUrl: `/api/media/${SHA}/thumb`,
		createdAt: NOW
	};
}

async function mockApi(page: Page) {
	const calls = { fetch: 0, summarize: 0, media: 0, upload: 0 };
	let item = itemBody('a1');
	let next: ReturnType<typeof itemBody> | null = null;

	await page.route('**/api/**', async (route: Route) => {
		const req = route.request();
		const url = new URL(req.url());
		const path = url.pathname;
		const method = req.method();

		if (path.startsWith('/api/media/')) {
			await route.fulfill({ status: 200, contentType: 'image/png', body: PNG });
			return;
		}
		if (path === '/api/items/upload' && method === 'POST') {
			calls.upload++;
			await route.fulfill({
				status: 201,
				json: {
					item: itemBody('img1', { kind: 'image', title: 'shot', media: [mediaBody()] }),
					merged: false
				}
			});
			return;
		}
		if (path === '/api/items/a1/media' && method === 'POST') {
			calls.media++;
			item = itemBody('a1', { media: [mediaBody()] });
			await route.fulfill({ json: { item } });
			return;
		}
		if (path === '/api/items/a1/fetch' && method === 'POST') {
			calls.fetch++;
			next = itemBody('a1', { summary: 'Fresh from the page.' });
			await route.fulfill({ json: { item: { ...item, state: 'queued' } } });
			return;
		}
		if (path === '/api/items/a1/summarize' && method === 'POST') {
			calls.summarize++;
			next = itemBody('a1', { summary: 'Rewritten by the model.' });
			await route.fulfill({ json: { item: { ...item, state: 'queued' } } });
			return;
		}
		if (path === '/api/items/a1' && method === 'GET') {
			if (next) {
				item = next;
				next = null;
			}
			await route.fulfill({ json: { item } });
			return;
		}
		if (path === '/api/items/a1/cover') {
			await route.fulfill({ status: 200, contentType: 'image/png', body: PNG });
			return;
		}
		if (path === '/api/items/a1/related') {
			await route.fulfill({ json: { items: [] } });
			return;
		}
		if (path === '/api/items/a1/highlights') {
			await route.fulfill({ json: { highlights: [] } });
			return;
		}
		if (path === '/api/items') {
			await route.fulfill({ json: { items: [item], next: null } });
			return;
		}
		if (path === '/api/status') {
			await route.fulfill({ json: { items_total: 1, failed: 0 } });
			return;
		}
		if (path === '/api/pending') {
			await route.fulfill({ json: { jobs: [] } });
			return;
		}
		if (path === '/api/attention') {
			await route.fulfill({ json: { items: [], total: 0 } });
			return;
		}
		if (path === '/api/spaces') {
			await route.fulfill({ json: { spaces: [], groups: [] } });
			return;
		}
		if (path === '/api/search') {
			await route.fulfill({ json: { items: [], next: null, hasMore: false } });
			return;
		}
		await route.fulfill({ json: {} });
	});
	return calls;
}

test('item page can force a fetch and a fresh summary', async ({ page }) => {
	const calls = await mockApi(page);
	await page.goto('/item/a1');
	await expect(page.getByRole('button', { name: 'Fetch page again' })).toBeVisible();
	await expect(page.getByRole('button', { name: 'Summarize again' })).toBeVisible();

	await page.getByRole('button', { name: 'Fetch page again' }).click();
	await expect(page.getByText('Read again.')).toBeVisible({ timeout: 8000 });
	await expect(page.getByText('Fresh from the page.')).toBeVisible();
	expect(calls.fetch).toBe(1);

	await page.getByRole('button', { name: 'Summarize again' }).click();
	await expect(page.getByText('Summary updated.')).toBeVisible({ timeout: 8000 });
	await expect(page.getByText('Rewritten by the model.')).toBeVisible();
	expect(calls.summarize).toBe(1);
});

test('item page adds a picture to the gallery', async ({ page }) => {
	const calls = await mockApi(page);
	await page.goto('/item/a1');
	await expect(page.getByRole('button', { name: 'Add images' })).toBeVisible();
	await page.locator('input[aria-label="Choose pictures to add"]').setInputFiles({
		name: 'shot.png',
		mimeType: 'image/png',
		buffer: PNG
	});
	await expect(page.getByText('Picture added.')).toBeVisible();
	expect(calls.media).toBe(1);
	const img = page.locator('.media-item img');
	await expect(img).toBeVisible();
	await expect(img).toHaveAttribute('src', `/api/media/${SHA}/thumb`);
});

test('composer saves a chosen image as a new item', async ({ page }) => {
	const calls = await mockApi(page);
	await page.goto('/');
	await page.locator('.fab').click();
	await expect(page.getByRole('dialog')).toBeVisible();
	await page.locator('input[aria-label="Choose images to add"]').setInputFiles({
		name: 'shot.png',
		mimeType: 'image/png',
		buffer: PNG
	});
	await expect(page.getByText('1 image chosen')).toBeVisible();
	await page.locator('.composer').getByRole('button', { name: 'Save' }).click();
	await expect(page.getByRole('dialog')).toBeHidden();
	await expect(page.getByText('Saved.')).toBeVisible();
	expect(calls.upload).toBe(1);
});

test('a local image item hides the text-pipeline actions', async ({ page }) => {
	await page.route('**/api/**', async (route) => {
		const path = new URL(route.request().url()).pathname;
		if (path === '/api/items/img1') {
			await route.fulfill({
				json: {
					item: itemBody('img1', {
						url: null,
						urlOriginal: '',
						title: 'shot',
						kind: 'image',
						localImage: true,
						media: [mediaBody()]
					})
				}
			});
			return;
		}
		if (path.startsWith('/api/media/')) {
			await route.fulfill({ status: 200, contentType: 'image/png', body: PNG });
			return;
		}
		if (path === '/api/items/img1/related') {
			await route.fulfill({ json: { items: [] } });
			return;
		}
		if (path === '/api/items/img1/highlights') {
			await route.fulfill({ json: { highlights: [] } });
			return;
		}
		await route.fulfill({ json: {} });
	});
	await page.goto('/item/img1');
	await expect(page.locator('.item-page')).toBeVisible();
	await expect(page.getByRole('button', { name: 'Summarize again' })).toHaveCount(0);
	await expect(page.getByRole('button', { name: 'Fetch page again' })).toHaveCount(0);
});

test('a URL-backed image item still offers Summarize again', async ({ page }) => {
	await page.route('**/api/**', async (route) => {
		const path = new URL(route.request().url()).pathname;
		if (path === '/api/items/img2') {
			await route.fulfill({
				json: {
					item: itemBody('img2', {
						url: 'https://example.test/photo',
						urlOriginal: 'https://example.test/photo',
						title: 'a photo page',
						kind: 'image'
					})
				}
			});
			return;
		}
		if (path === '/api/items/img2/related') {
			await route.fulfill({ json: { items: [] } });
			return;
		}
		if (path === '/api/items/img2/highlights') {
			await route.fulfill({ json: { highlights: [] } });
			return;
		}
		await route.fulfill({ json: {} });
	});
	await page.goto('/item/img2');
	await expect(page.locator('.item-page')).toBeVisible();
	await expect(page.getByRole('button', { name: 'Summarize again' })).toBeVisible();
	await expect(page.getByRole('button', { name: 'Fetch page again' })).toBeVisible();
});
