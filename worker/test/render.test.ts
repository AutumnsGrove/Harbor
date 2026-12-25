import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
	ARCHIVE_HTML_MAX_BYTES,
	SCHEDULED_BROWSER_BUDGET_MS,
	SCREENSHOT_HEIGHT,
	SCREENSHOT_WIDTH,
} from '../src/constants';
import {
	archiveKey,
	normaliseForHash,
	sha256HexBytes,
	stripActiveContent,
	utcDay,
	type BrowserLike,
	type RenderPageLike,
} from '../src/render';
import { validate } from '../src/validate';
import type { Env } from '../src/types';
import { call, env, resetAll, seedTokens, TOKENS } from './helpers';

beforeEach(async () => {
	await resetAll();
	await seedTokens();
});

const PAGE_HTML =
	'<!doctype html><html><head><title>Harbor</title></head><body>' +
	'<p>At dawn the keeper walks the pier.</p>' +
	'<script>alert("x")</script>' +
	'<img src="https://example.test/pier.jpg" onerror="alert(1)">' +
	'<a href="javascript:alert(2)">bad</a>' +
	'</body></html>';
const SCREENSHOT = new Uint8Array([0xff, 0xd8, 0xff, 0xe0, 1, 2, 3, 4]);
const PDF = new Uint8Array([0x25, 0x50, 0x44, 0x46, 5, 6, 7]);

interface FakeOptions {
	delayMs?: number;
	html?: string;
	fail?: Partial<Record<'goto' | 'content' | 'screenshot' | 'pdf', string>>;
}

class FakePage implements RenderPageLike {
	closed = false;
	viewport: { width: number; height: number } | null = null;
	gotoURL = '';
	fail: NonNullable<FakeOptions['fail']>;
	delayMs: number;
	html: string;

	constructor(options: FakeOptions = {}) {
		this.fail = options.fail ?? {};
		this.delayMs = options.delayMs ?? 0;
		this.html = options.html ?? PAGE_HTML;
	}

	private pause(): Promise<void> {
		return new Promise((resolve) => setTimeout(resolve, this.delayMs));
	}

	async setViewport(view: { width: number; height: number }): Promise<void> {
		this.viewport = view;
		await this.pause();
	}

	async goto(url: string): Promise<void> {
		this.gotoURL = url;
		await this.pause();
		if (this.fail.goto) throw new Error(this.fail.goto);
	}

	async content(): Promise<string> {
		await this.pause();
		if (this.fail.content) throw new Error(this.fail.content);
		return this.html;
	}

	async screenshot(): Promise<Uint8Array> {
		await this.pause();
		if (this.fail.screenshot) throw new Error(this.fail.screenshot);
		return SCREENSHOT;
	}

	async pdf(): Promise<Uint8Array> {
		await this.pause();
		if (this.fail.pdf) throw new Error(this.fail.pdf);
		return PDF;
	}

	async close(): Promise<void> {
		this.closed = true;
	}
}

class FakeBrowser implements BrowserLike {
	closed = false;
	pages: FakePage[] = [];
	page: FakePage;

	constructor(options: FakeOptions = {}) {
		this.page = new FakePage(options);
	}

	async newPage(): Promise<RenderPageLike> {
		this.pages.push(this.page);
		return this.page;
	}

	async close(): Promise<void> {
		this.closed = true;
	}
}

const offlineFetcher = async () => new Response('not found', { status: 404 });

function withLauncher(
	fake: FakeBrowser | (() => Promise<BrowserLike>),
	fetcher: (url: string, init: RequestInit) => Promise<Response> = offlineFetcher,
): Env {
	const launcher = typeof fake === 'function' ? fake : async () => fake;
	return {
		...(env as unknown as Env),
		RENDER_LAUNCHER: launcher,
		ARCHIVE_FETCHER: fetcher,
	} as Env;
}

function render(body: unknown, e: Env) {
	return call('POST', '/render', {
		token: TOKENS.potato,
		body: JSON.stringify(body),
		env: e,
	});
}

const baseBody = {
	item_id: 'item-1',
	url: 'https://example.test/article',
	kinds: ['html', 'screenshot'],
};

describe('POST /render', () => {
	it('writes HTML and screenshot to R2 and returns keys and content hashes', async () => {
		const browser = new FakeBrowser();
		const res = await render(baseBody, withLauncher(browser));
		expect(res.res.status, res.text).toBe(200);
		const body = res.json<{
			item_id: string;
			url: string;
			content_hash: string;
			browser_ms: number;
			results: Record<string, { ok: boolean; key?: string; bytes?: number; sha256?: string; ms: number }>;
		}>();

		// The response is a contract-valid result, not just whatever the code built.
		const validated = validate('render-result', body);
		expect(validated.valid, JSON.stringify(validated.errors)).toBe(true);

		const html = stripActiveContent(PAGE_HTML);
		const htmlBytes = new TextEncoder().encode(html);
		const htmlSha = await sha256HexBytes(htmlBytes);
		const shotSha = await sha256HexBytes(SCREENSHOT);
		expect(body.item_id).toBe('item-1');
		expect(body.content_hash).toBe(htmlSha);
		expect(body.results.html).toMatchObject({
			ok: true,
			key: archiveKey('item-1', 'html'),
			bytes: htmlBytes.byteLength,
			sha256: htmlSha,
		});
		expect(body.results.screenshot).toMatchObject({
			ok: true,
			key: archiveKey('item-1', 'screenshot'),
			bytes: SCREENSHOT.byteLength,
			sha256: shotSha,
		});
		expect(body.results.pdf).toBeUndefined();

		const storedHTML = await (env as unknown as Env).BUCKET.get('archives/item-1/html');
		expect(storedHTML).not.toBeNull();
		expect(storedHTML!.httpMetadata?.contentType).toBe('text/html; charset=utf-8');
		const storedText = await storedHTML!.text();
		expect(storedText).toBe(html);
		expect(storedText).not.toContain('<script');
		expect(storedText).not.toContain('onerror');
		expect(storedText).not.toContain('javascript:');
		expect(storedText).toContain('At dawn the keeper walks the pier.');

		const storedShot = await (env as unknown as Env).BUCKET.get('archives/item-1/screenshot');
		expect(new Uint8Array(await storedShot!.arrayBuffer())).toEqual(SCREENSHOT);
		expect(storedShot!.httpMetadata?.contentType).toBe('image/jpeg');

		// One session, one page, viewport set to the S4 size, URL actually opened.
		expect(browser.pages.length).toBe(1);
		expect(browser.page.viewport).toEqual({ width: SCREENSHOT_WIDTH, height: SCREENSHOT_HEIGHT });
		expect(browser.page.gotoURL).toBe('https://example.test/article');
		expect(browser.page.closed).toBe(true);
		expect(browser.closed).toBe(true);

		const rows = await (env as unknown as Env).DB.prepare('SELECT * FROM renders ORDER BY r2_key').all<{
			r2_key: string;
			kind: string;
			sha256: string;
		}>();
		expect((rows.results ?? []).map((r) => [r.r2_key, r.kind, r.sha256])).toEqual([
			['archives/item-1/html', 'html', htmlSha],
			['archives/item-1/screenshot', 'screenshot', shotSha],
		]);
	});

	it('renders a partial result: a failed content stage leaves the screenshot', async () => {
		const browser = new FakeBrowser({ fail: { content: 'content blew up' } });
		const res = await render(baseBody, withLauncher(browser));
		expect(res.res.status, res.text).toBe(200);
		const body = res.json<{
			content_hash: string;
			results: Record<string, { ok: boolean; error?: string; key?: string }>;
		}>();
		expect(body.content_hash).toBe('');
		expect(body.results.html?.ok).toBe(false);
		expect(body.results.html?.error).toContain('content blew up');
		expect(body.results.screenshot?.ok).toBe(true);
		expect(body.results.screenshot?.key).toBe('archives/item-1/screenshot');
		expect(await (env as unknown as Env).BUCKET.head('archives/item-1/html')).toBeNull();
		expect(await (env as unknown as Env).BUCKET.head('archives/item-1/screenshot')).not.toBeNull();
		expect(validate('render-result', body).valid).toBe(true);
	});

	it('keeps html and screenshot when the PDF stage fails', async () => {
		const browser = new FakeBrowser({ fail: { pdf: 'pdf blew up' } });
		const res = await render(baseBody_All(), withLauncher(browser));
		expect(res.res.status, res.text).toBe(200);
		const body = res.json<{
			results: Record<string, { ok: boolean; error?: string }>;
		}>();
		expect(body.results.html?.ok).toBe(true);
		expect(body.results.screenshot?.ok).toBe(true);
		expect(body.results.pdf).toMatchObject({ ok: false, error: 'pdf blew up' });
		expect(await (env as unknown as Env).BUCKET.head('archives/item-1/pdf')).toBeNull();
		expect(validate('render-result', body).valid).toBe(true);
	});

	it('renders a PDF on demand into its own key', async () => {
		const browser = new FakeBrowser();
		const res = await render(
			{ item_id: 'item-1', url: 'https://example.test/article', kinds: ['pdf'] },
			withLauncher(browser),
		);
		expect(res.res.status, res.text).toBe(200);
		const body = res.json<{
			content_hash: string;
			results: Record<string, { ok: boolean; key?: string; sha256?: string }>;
		}>();
		expect(body.content_hash).toBe('');
		expect(body.results.pdf).toMatchObject({ ok: true, key: 'archives/item-1/pdf' });
		expect(body.results.html).toBeUndefined();
		const stored = await (env as unknown as Env).BUCKET.get('archives/item-1/pdf');
		expect(stored!.httpMetadata?.contentType).toBe('application/pdf');
		expect(new Uint8Array(await stored!.arrayBuffer())).toEqual(PDF);
	});

	it('reports every requested kind failed when navigation fails, and still closes', async () => {
		const browser = new FakeBrowser({ fail: { goto: 'net::ERR_NAME_NOT_RESOLVED' } });
		const res = await render(baseBody, withLauncher(browser));
		expect(res.res.status, res.text).toBe(200);
		const body = res.json<{ results: Record<string, { ok: boolean; error?: string }> }>();
		expect(body.results.html).toMatchObject({ ok: false });
		expect(body.results.screenshot).toMatchObject({ ok: false });
		expect(body.results.html?.error).toContain('navigation failed');
		expect(browser.closed).toBe(true);
		expect(await (env as unknown as Env).BUCKET.head('archives/item-1/html')).toBeNull();
	});

	it('answers 502 when the browser cannot launch, without writing anything', async () => {
		let launches = 0;
		const res = await render(
			baseBody,
			withLauncher(async () => {
				launches++;
				throw new Error('connection refused');
			}),
		);
		expect(launches).toBe(1);
		expect(res.res.status).toBe(502);
		expect(res.json<{ error: string; detail: string }>()).toMatchObject({
			error: 'browser launch failed',
			detail: 'connection refused',
		});
		expect(await (env as unknown as Env).BUCKET.head('archives/item-1/html')).toBeNull();
		const rows = await (env as unknown as Env).DB.prepare('SELECT COUNT(*) AS n FROM renders').first<{ n: number }>();
		expect(rows?.n).toBe(0);
	});

	it('maps the free plan time limit to 429 with a retry-after', async () => {
		const res = await render(
			baseBody,
			withLauncher(async () => {
				throw new Error('Browser time limit exceeded for today');
			}),
		);
		expect(res.res.status).toBe(429);
		expect(Number(res.res.headers.get('retry-after'))).toBeGreaterThan(0);
		expect(res.json<{ error: string }>().error).toContain('time limit exceeded');
	});

	it('never blocks new saves on the scheduled budget, while scheduled work stops at 450 s', async () => {
		const db = (env as unknown as Env).DB;
		const day = utcDay(Date.now());
		const now = Math.floor(Date.now() / 1000);
		await db
			.prepare('INSERT INTO browser_usage (day, scheduled_ms, total_ms, updated_at) VALUES (?, ?, ?, ?)')
			.bind(day, SCHEDULED_BROWSER_BUDGET_MS, SCHEDULED_BROWSER_BUDGET_MS, now)
			.run();

		let launches = 0;
		const blocked = await render(
			{ ...baseBody, scheduled: true },
			withLauncher(async () => {
				launches++;
				return new FakeBrowser({ delayMs: 5 });
			}),
		);
		expect(blocked.res.status).toBe(429);
		expect(launches).toBe(0);
		expect(Number(blocked.res.headers.get('retry-after'))).toBeGreaterThan(0);
		expect(blocked.json<{ error: string }>().error).toContain('browser budget');

		// A new save (scheduled false/absent) still renders and only adds to total_ms.
		const save = await render(
			{ ...baseBody, item_id: 'item-2' },
			withLauncher(async () => new FakeBrowser({ delayMs: 5 })),
		);
		expect(save.res.status, save.text).toBe(200);
		expect(launches).toBe(0);
		const row = await db
			.prepare('SELECT scheduled_ms, total_ms FROM browser_usage WHERE day = ?')
			.bind(day)
			.first<{ scheduled_ms: number; total_ms: number }>();
		expect(row?.scheduled_ms).toBe(SCHEDULED_BROWSER_BUDGET_MS);
		expect(row?.total_ms).toBeGreaterThan(SCHEDULED_BROWSER_BUDGET_MS);
	});

	it('adds a scheduled render to both counters when under budget', async () => {
		const db = (env as unknown as Env).DB;
		const day = utcDay(Date.now());
		const now = Math.floor(Date.now() / 1000);
		await db
			.prepare('INSERT INTO browser_usage (day, scheduled_ms, total_ms, updated_at) VALUES (?, ?, ?, ?)')
			.bind(day, 100, 200, now)
			.run();
		const res = await render(
			{ ...baseBody, item_id: 'item-3', scheduled: true },
			withLauncher(async () => new FakeBrowser({ delayMs: 5 })),
		);
		expect(res.res.status, res.text).toBe(200);
		const row = await db
			.prepare('SELECT scheduled_ms, total_ms FROM browser_usage WHERE day = ?')
			.bind(day)
			.first<{ scheduled_ms: number; total_ms: number }>();
		expect(row?.scheduled_ms).toBeGreaterThan(100);
		expect(row?.total_ms).toBeGreaterThan(200);
	});

	it('refuses malformed bodies, bad item ids, private URLs and unknown kinds', async () => {
		const e = withLauncher(new FakeBrowser());
		const bad: unknown[] = [
			{ item_id: 'item-1', url: 'ftp://example.test/a' },
			{ item_id: '../other', url: 'https://example.test/a' },
			{ item_id: 'item-1', url: 'https://example.test/a', kinds: ['markdown'] },
			{ item_id: 'item-1', url: 'https://example.test/a', kinds: [] },
			{ item_id: 'item-1' },
		];
		for (const body of bad) {
			const res = await render(body, e);
			expect(res.res.status, JSON.stringify(body)).toBe(400);
		}
		for (const url of [
			'http://127.0.0.1/x',
			'http://localhost:8897/x',
			'http://[::1]/',
			'https://10.0.0.5/',
			'http://[fc00::1]/',
			'http://[fd00:ec2::254]/',
			'http://[::ffff:127.0.0.1]/',
			'http://[fe80::1]/',
		]) {
			const res = await render({ item_id: 'item-1', url }, e);
			expect(res.res.status, url).toBe(400);
		}
		// A public IPv6 literal is not loopback/private.
		expect((await render({ item_id: 'item-1', url: 'https://[2001:db8::1]/' }, e)).res.status).toBe(200);
		expect((await render({ item_id: 'item-1', url: 'https://example.test/a' }, e)).res.status).toBe(200);
	});

	it('inlines archive assets after closing the browser and logs how many were skipped', async () => {
		const pageHtml =
			'<!doctype html><html><head><link rel="stylesheet" href="/theme.css"></head>' +
			'<body><p>dawn</p><script>alert(1)</script><img src="/pier.jpg" alt="pier"></body></html>';
		const browser = new FakeBrowser({ html: pageHtml });
		let fetchedAfterClose = false;
		const fetcher = async (url: string) => {
			if (!browser.closed) fetchedAfterClose = true;
			if (url === 'https://example.test/theme.css') {
				return new Response('.hero{background:url(/bg.png)}', {
					headers: { 'content-type': 'text/css' },
				});
			}
			if (url === 'https://example.test/bg.png') {
				return new Response(new Uint8Array([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]), {
					headers: { 'content-type': 'image/png' },
				});
			}
			if (url === 'https://example.test/pier.jpg') {
				return new Response(new Uint8Array([0xff, 0xd8, 0xff, 0xe0]), {
					headers: { 'content-type': 'image/jpeg' },
				});
			}
			return new Response('not found', { status: 404 });
		};
		const log = vi.spyOn(console, 'log').mockImplementation(() => undefined);
		try {
			const res = await render(baseBody, withLauncher(browser, fetcher));
			expect(res.res.status, res.text).toBe(200);
			const body = res.json<{ content_hash: string; results: Record<string, { ok: boolean; sha256?: string }> }>();
			expect(validate('render-result', body).valid).toBe(true);
			expect(fetchedAfterClose).toBe(false);

			const stored = await (env as unknown as Env).BUCKET.get('archives/item-1/html');
			const text = await stored!.text();
			expect(text).toContain('<style>');
			expect(text).toContain('url("data:image/png;base64,');
			expect(text).toContain('src="data:image/jpeg;base64,');
			expect(text).not.toContain('<script');
			expect(text).not.toContain('alert(1)');
			const sha = await sha256HexBytes(new TextEncoder().encode(text));
			expect(body.content_hash).toBe(sha);
			expect(body.results.html?.sha256).toBe(sha);

			const logged = log.mock.calls.map((args) => String(args[0])).find((line) => line.includes('archive html inlined'));
			expect(logged).toBeDefined();
			expect(JSON.parse(logged!)).toMatchObject({
				message: 'archive html inlined',
				inlined: 3,
				skipped: 0,
			});
		} finally {
			log.mockRestore();
		}
	});

	it('does not rewrite R2 or the renders row when a re-render produces the same bytes', async () => {
		let puts = 0;
		const baseBucket = (env as unknown as Env).BUCKET;
		const bucket = new Proxy(baseBucket, {
			get(target, prop) {
				if (prop === 'put') {
					return async (...args: unknown[]) => {
						puts++;
						return (target.put as (...a: unknown[]) => unknown)(...args);
					};
				}
				const value = Reflect.get(target, prop, target);
				return typeof value === 'function' ? value.bind(target) : value;
			},
		});
		const envWith = (browser: FakeBrowser): Env =>
			({ ...(withLauncher(browser) as unknown as Env), BUCKET: bucket }) as unknown as Env;
		const row= async () =>
			(await (env as unknown as Env).DB.prepare(
				'SELECT r2_key, sha256, updated_at FROM renders ORDER BY r2_key'
			).all<{ r2_key: string; sha256: string; updated_at: number }>()).results ?? [];

		const first = await render(baseBody, envWith(new FakeBrowser()));
		expect(first.res.status, first.text).toBe(200);
		expect(puts).toBe(2); // html + screenshot
		const firstRows = await row();
		expect(firstRows.length).toBe(2);

		// Let the second be a lot later in renders.updated_at terms; the unchanged
		// bytes must not touch R2 or the renders rows.
		await new Promise((resolve) => setTimeout(resolve, 1100));
		const second = await render(baseBody, envWith(new FakeBrowser()));
		expect(second.res.status, second.text).toBe(200);
		expect(puts).toBe(2);
		expect(await row()).toEqual(firstRows);

		// A changed page rewrites the HTML object (and its renders row) while the
		// byte-identical screenshot is still left alone.
		const changedHTML = PAGE_HTML.replace('At dawn the keeper walks the pier.', 'Changed words.');
		const third = await render(baseBody, envWith(new FakeBrowser({ html: changedHTML })));
		expect(third.res.status, third.text).toBe(200);
		expect(puts).toBe(3);
		const thirdRows = await row();
		const htmlBefore = firstRows.find((r) => r.r2_key === 'archives/item-1/html');
		const htmlAfter = thirdRows.find((r) => r.r2_key === 'archives/item-1/html');
		expect(htmlBefore?.sha256).not.toBe(htmlAfter?.sha256);
	}, 15_000);

	it('normalises volatile render tokens so generated ids do not churn the archive', async () => {
		expect(normaliseForHash('<div id="mermaid-1798153767128" nonce="abc123">x</div>')).toBe(
			'<div id="mermaid-volatile" nonce="volatile">x</div>'
		);
		expect(
			normaliseForHash('<svg id="chart-1798153767128"></svg><style>#chart-1798153767128{color:#123456}</style>')
		).toBe('<svg id="chart-N"></svg><style>#chart-N{color:#123456}</style>');

		let puts = 0;
		const baseBucket = (env as unknown as Env).BUCKET;
		const bucket = new Proxy(baseBucket, {
			get(target, prop) {
				if (prop === 'put') {
					return async (...args: unknown[]) => {
						puts++;
						return (target.put as (...a: unknown[]) => unknown)(...args);
					};
				}
				const value = Reflect.get(target, prop, target);
				return typeof value === 'function' ? value.bind(target) : value;
			},
		});
		const envWith = (html: string): Env =>
			({
				...(withLauncher(new FakeBrowser({ html })) as unknown as Env),
				BUCKET: bucket,
			}) as unknown as Env;
		const body = { item_id: 'item-1', url: 'https://example.test/live', kinds: ['html'] };
		const page = (stamp: string, nonce: string, words: string) =>
			`<div id="mermaid-${stamp}" nonce="${nonce}">${words}</div>` +
			`<style>#mermaid-${stamp}{fill:red}</style><p>same page</p>`;

		const first = await render(body, envWith(page('1798153767128', 'abc', 'same words')));
		expect(first.res.status, first.text).toBe(200);
		const firstBody = first.json<{ content_hash: string; results: { html: { sha256: string } } }>();
		expect(puts).toBe(1);
		expect(firstBody.content_hash).not.toBe(firstBody.results.html.sha256);

		const second = await render(body, envWith(page('1798153796709', 'xyz', 'same words')));
		expect(second.res.status, second.text).toBe(200);
		const secondBody = second.json<{ content_hash: string; results: { html: { sha256: string } } }>();
		expect(secondBody.content_hash).toBe(firstBody.content_hash);
		expect(secondBody.results.html.sha256).toBe(firstBody.results.html.sha256);
		expect(puts).toBe(1); // unchanged normalised content: no second R2 put

		const third = await render(body, envWith(page('1798153799999', 'zzz', 'new words')));
		expect(third.res.status, third.text).toBe(200);
		const thirdBody = third.json<{ content_hash: string; results: { html: { sha256: string } } }>();
		expect(thirdBody.content_hash).not.toBe(firstBody.content_hash);
		expect(thirdBody.results.html.sha256).not.toBe(firstBody.results.html.sha256);
		expect(puts).toBe(2); // a real content change still rewrites
	}, 15_000);

	it('says so when no browser binding is configured', async () => {
		const e = { ...(env as unknown as Env), BROWSER: undefined, RENDER_LAUNCHER: undefined } as Env;
		const res = await render(baseBody, e);
		expect(res.res.status).toBe(503);
		expect(res.json<{ error: string }>().error).toContain('not configured');
	});

	it('refuses a door token with no side effects', async () => {
		const res = await call('POST', '/render', {
			token: TOKENS.shortcut,
			body: JSON.stringify(baseBody),
			env: withLauncher(new FakeBrowser()),
		});
		expect(res.res.status).toBe(403);
		expect(await (env as unknown as Env).BUCKET.head('archives/item-1/html')).toBeNull();
	});
});

function baseBody_All() {
	return { ...baseBody, kinds: ['html', 'screenshot', 'pdf'] };
}

describe('stripActiveContent', () => {
	it('removes scripts, event handlers and javascript: URLs but keeps content', () => {
		const out = stripActiveContent(PAGE_HTML);
		expect(out).toContain('<p>At dawn the keeper walks the pier.</p>');
		expect(out).toContain('src="https://example.test/pier.jpg"');
		expect(out).not.toMatch(/<script/i);
		expect(out).not.toContain('alert("x")');
		expect(out).not.toContain('onerror');
		expect(out).not.toContain('javascript:');
		expect(out).not.toContain('alert(2)');
	});

	it('is idempotent and leaves ordinary markup and text alone', () => {
		const once = stripActiveContent(PAGE_HTML);
		expect(stripActiveContent(once)).toBe(once);
		const text = '<p>5 &lt; 6 and onerror is just a word here.</p>';
		expect(stripActiveContent(text)).toBe(text);
	});

	it('does not stop at a > inside a quoted attribute', () => {
		const tricky =
			'<img alt=">" onerror="alert(1)">' +
			'<a title="x > y" href="javascript:alert(2)">click</a>' +
			'<script type="a>b">alert(3)</script>' +
			'<p>kept</p>';
		const out = stripActiveContent(tricky);
		expect(out).not.toContain('onerror');
		expect(out).not.toContain('javascript:');
		expect(out).not.toContain('alert(3)');
		expect(out).toContain('alt=">"');
		expect(out).toContain('title="x > y"');
		expect(out).toContain('<p>kept</p>');
	});

	it('closes comments the way HTML does and removes slash-separated attributes', () => {
		const probes: [string, string[]][] = [
			['<!--><script>alert(1)</script>-->', ['<script', 'alert(1)']],
			['<!---><script>alert(1)</script>', ['<script', 'alert(1)']],
			['<svg/onload=alert(1)>', ['onload', 'alert(1)']],
			['<a/href=javascript:alert(1)>x</a>', ['javascript:', 'alert(1)']],
			['<img src=x" onerror=alert(1)>', ['onerror', 'alert(1)']],
			['<img alt="a>b" onerror="x">', ['onerror']],
			['<a href="java&#x73;cript:alert(1)">x</a>', ['javascript:', 'java&#x73;cript:']],
			['<a href="java&#115;cript&colon;alert(1)">x</a>', ['javascript:', '&#115;']],
			['<img src=x="><script>alert(1)</script>" >', ['<script', 'alert(1)']],
			['<img =" ><script>alert(1)</script>" >', ['<script', 'alert(1)']],
			['<div foo/="><script>alert(1)</script>">', ['<script', 'alert(1)']],
			['<div foo /="><script>alert(1)</script>">', ['<script', 'alert(1)']],
		];
		for (const [input, forbidden] of probes) {
			const out = stripActiveContent(input);
			for (const needle of forbidden) expect(out, input).not.toContain(needle);
		}
		// Ordinary comments are dropped, not copied, and normal markup survives.
		expect(stripActiveContent('<!-- note --> <p>kept</p>')).toBe(' <p>kept</p>');
		expect(stripActiveContent('<p>before</p><img onerror="x"')).toBe('<p>before</p>');
	});

	it('caps the accepted HTML at 20 MB (constant is cited by the route)', () => {
		expect(ARCHIVE_HTML_MAX_BYTES).toBe(20 * 1024 * 1024);
	});
});
