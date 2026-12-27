import { describe, expect, it } from 'vitest';
import { ARCHIVE_ASSET_MAX_BYTES, ARCHIVE_HTML_MAX_BYTES } from '../src/constants';
import { inlineAssets, type AssetFetcher } from '../src/inline';
import { stripActiveContent } from '../src/render';

const PAGE_URL = 'https://example.test/articles/one/';
const JPEG = new Uint8Array([0xff, 0xd8, 0xff, 0xe0, 1, 2, 3, 4]);
const PNG = new Uint8Array([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 9, 8, 7, 6]);

interface Route {
	status?: number;
	type?: string;
	location?: string;
	body: string | Uint8Array;
}

function fakeFetcher(routes: Record<string, Route>): { fetcher: AssetFetcher; calls: string[] } {
	const calls: string[] = [];
	const fetcher: AssetFetcher = async (url) => {
		calls.push(url);
		const route = routes[url];
		if (!route) {
			return new Response('not found', { status: 404, headers: { 'content-type': 'text/plain' } });
		}
		const headers: Record<string, string> = {};
		if (route.type) headers['content-type'] = route.type;
		if (route.location) headers.location = route.location;
		return new Response(route.body as BodyInit, {
			status: route.status ?? 200,
			headers,
		});
	};
	return { fetcher, calls };
}

describe('inlineAssets', () => {
	it('inlines a stylesheet, its CSS images and an img as data URIs', async () => {
		const { fetcher, calls } = fakeFetcher({
			'https://example.test/theme.css': {
				type: 'text/css',
				body: '.hero{background:url("/bg.png")} @font-face{src:url(/f.woff2) format("woff2")}',
			},
			'https://example.test/bg.png': { type: 'image/png', body: PNG },
			'https://example.test/pic.jpg': { type: 'image/jpeg', body: JPEG },
		});
		const html =
			'<html><head><link rel="stylesheet" href="/theme.css" media="screen"></head>' +
			'<body><p>dawn</p><img src="/pic.jpg" alt="pier"></body></html>';
		const out = await inlineAssets(html, PAGE_URL, { fetcher });

		expect(out.html).toContain('<style media="screen">');
		expect(out.html).not.toContain('href="/theme.css"');
		expect(out.html).toContain('background:url("data:image/png;base64,');
		expect(out.html).toContain('src="data:image/jpeg;base64,');
		expect(out.html).toContain('alt="pier"');
		expect(out.html).toContain('<p>dawn</p>');
		// The font reference stays as-is and is counted as skipped.
		expect(out.html).toContain('url(/f.woff2)');
		expect(out.inlined).toBe(3);
		expect(out.skipped).toBe(1);
		expect(calls.sort()).toEqual(
			[
				'https://example.test/bg.png',
				'https://example.test/pic.jpg',
				'https://example.test/theme.css',
			].sort(),
		);
	});

	it('inlines img inside existing <style> blocks and resolves CSS urls against the stylesheet', async () => {
		const { fetcher } = fakeFetcher({
			'https://example.test/css/site.css': {
				type: 'text/css',
				body: '.a{background:url(../img/bg.png)} .b{background:url(other.css)}',
			},
			'https://example.test/img/bg.png': { type: 'image/png', body: PNG },
			'https://example.test/css/other.css': { type: 'text/css', body: '.x{}' },
			'https://example.test/bg2.png': { type: 'image/jpeg', body: JPEG },
		});
		const html =
			'<head><link rel="stylesheet" href="/css/site.css">' +
			'<style>.inline{background:url("https://example.test/bg2.png")}</style></head>';
		const out = await inlineAssets(html, PAGE_URL, { fetcher });
		expect(out.html).toContain('.inline{background:url("data:image/jpeg;base64,');
		expect(out.html).toContain('.a{background:url("data:image/png;base64,');
		// A CSS url() that is not an image (another stylesheet) is skipped, left as-is.
		expect(out.html).toContain('url(other.css)');
		expect(out.inlined).toBe(3);
		expect(out.skipped).toBe(1);
	});

	it('never lets inlined CSS close the style element early', async () => {
		const { fetcher } = fakeFetcher({
			'https://example.test/x.css': {
				type: 'text/css',
				body: 'a{color:red}</STYLE><script>alert(1)</script>',
			},
		});
		const out = await inlineAssets('<link rel="stylesheet" href="/x.css"><p>ok</p>', PAGE_URL, {
			fetcher,
		});
		// Exactly one real closer: the one this inliner emitted. The stylesheet's
		// own `</STYLE` is escaped, so the script text stays inside style rawtext.
		const closers = out.html.toLowerCase().split('</style').length - 1;
		expect(closers).toBe(1);
		expect(out.html).toContain('<\\/STYLE>');
		expect(out.html.slice(out.html.lastIndexOf('</style>') + '</style>'.length)).toBe('<p>ok</p>');
	});

	it('strips scripts and handlers before inlining and keeps them stripped', async () => {
		const { fetcher } = fakeFetcher({
			'https://example.test/a.png': { type: 'image/png', body: PNG },
		});
		const page =
			'<p>keep</p><script>alert("x")</script>' +
			'<img src="/a.png" onerror="alert(2)"><a href="javascript:alert(3)">x</a>';
		const sanitized = stripActiveContent(page);
		const out = await inlineAssets(sanitized, PAGE_URL, { fetcher });
		expect(out.html).not.toMatch(/<script/i);
		expect(out.html).not.toContain('onerror');
		expect(out.html).not.toContain('javascript:');
		expect(out.html).toContain('src="data:image/png;base64,');
		expect(out.html).toContain('<p>keep</p>');
	});

	it('enforces the per-asset cap and the constants are the recorded values', async () => {
		expect(ARCHIVE_ASSET_MAX_BYTES).toBe(200 * 1024);
		expect(ARCHIVE_HTML_MAX_BYTES).toBe(20 * 1024 * 1024);
		const { fetcher } = fakeFetcher({
			'https://example.test/big.png': { type: 'image/png', body: PNG },
			'https://example.test/small.png': { type: 'image/png', body: PNG.subarray(0, 8) },
		});
		const html = '<img src="/big.png"><img src="/small.png">';
		const out = await inlineAssets(html, PAGE_URL, { fetcher, maxAssetBytes: 8 });
		// big.png is 12 bytes > 8; small.png is 8 bytes (a full PNG signature).
		expect(out.html).toContain('src="/big.png"');
		expect(out.html).toContain('src="data:image/png;base64,');
		expect(out.inlined).toBe(1);
		expect(out.skipped).toBe(1);
	});

	it('enforces the total HTML size cap and skips assets that would overflow it', async () => {
		const { fetcher } = fakeFetcher({
			'https://example.test/a.jpg': { type: 'image/jpeg', body: JPEG },
			'https://example.test/b.jpg': { type: 'image/jpeg', body: JPEG },
		});
		const html = '<img src="/a.jpg"><img src="/b.jpg">';
		const maxTotalBytes = new TextEncoder().encode(html).byteLength + 30;
		const out = await inlineAssets(html, PAGE_URL, { fetcher, maxTotalBytes });
		expect(out.inlined).toBe(1);
		expect(out.skipped).toBe(1);
		expect(new TextEncoder().encode(out.html).byteLength).toBeLessThanOrEqual(maxTotalBytes);
		// The first image is inlined, the second keeps its original reference.
		expect(out.html).toContain('data:image/jpeg;base64,');
		expect(out.html).toContain('src="/b.jpg"');
	});

	it('skips non-image content, failed fetches, private URLs and data URIs stay untouched', async () => {
		let rejected = 0;
		const fetcher: AssetFetcher = async (url) => {
			if (url === 'https://example.test/html.png') {
				return new Response('<html>soft 404</html>', { headers: { 'content-type': 'text/html' } });
			}
			if (url === 'https://example.test/boom.png') {
				rejected++;
				throw new Error('network down');
			}
			return new Response('nf', { status: 404 });
		};
		const html =
			'<img src="/html.png"><img src="/boom.png"><img src="http://127.0.0.1/x.png">' +
			'<img src="data:image/png;base64,AAAA"><img src="/missing.png">';
		const out = await inlineAssets(html, PAGE_URL, { fetcher });
		expect(rejected).toBe(1);
		expect(out.inlined).toBe(0);
		// html.png, boom.png, 127.0.0.1 and missing.png all skipped; data: not counted.
		expect(out.skipped).toBe(4);
		expect(out.html).toContain('src="http://127.0.0.1/x.png"');
		expect(out.html).toContain('src="data:image/png;base64,AAAA"');
	});

	it('times out a hanging asset without failing the archive', async () => {
		const hanging: AssetFetcher = (_url, init) =>
			new Promise((_resolve, reject) => {
				init.signal?.addEventListener('abort', () => reject(new Error('aborted')));
			});
		const started = Date.now();
		const out = await inlineAssets('<p>keep</p><img src="/slow.png">', PAGE_URL, {
			fetcher: hanging,
			assetTimeoutMs: 20,
		});
		expect(out.skipped).toBe(1);
		expect(out.html).toContain('<p>keep</p>');
		expect(out.html).toContain('src="/slow.png"');
		expect(Date.now() - started).toBeLessThan(2000);
	});

	it('refuses a redirect to a private address without following it', async () => {
		const calls: string[] = [];
		const redirects: (string | undefined)[] = [];
		const fetcher: AssetFetcher = async (url, init) => {
			calls.push(url);
			redirects.push(init.redirect);
			if (url === 'https://example.test/go.png') {
				const target = 'http://127.0.0.1/secret.png';
				if (init.redirect !== 'manual') {
					// What fetch does with redirect: 'follow' (the SSRF bug): the
					// Worker connects to the private target before seeing res.url.
					calls.push(target);
					return new Response(PNG, { status: 200, headers: { 'content-type': 'image/png' } });
				}
				return new Response(null, { status: 302, headers: { location: target } });
			}
			return new Response(PNG, { status: 200, headers: { 'content-type': 'image/png' } });
		};
		const out = await inlineAssets('<img src="/go.png">', PAGE_URL, { fetcher });
		expect(redirects).toEqual(['manual']);
		expect(calls).toEqual(['https://example.test/go.png']);
		expect(out.inlined).toBe(0);
		expect(out.skipped).toBe(1);
		expect(out.html).toContain('src="/go.png"');
	});

	it('resolves CSS urls against the final URL after a redirect', async () => {
		const { fetcher, calls } = fakeFetcher({
			'https://example.test/go.css': { status: 302, location: '/v2/go.css', body: '' },
			'https://example.test/v2/go.css': {
				type: 'text/css',
				body: '.a{background:url(../img/bg.png)}',
			},
			'https://example.test/img/bg.png': { type: 'image/png', body: PNG },
		});
		const out = await inlineAssets('<link rel="stylesheet" href="/go.css"><p>ok</p>', PAGE_URL, {
			fetcher,
		});
		expect(out.inlined).toBe(2);
		expect(out.skipped).toBe(0);
		expect(out.html).toContain('.a{background:url("data:image/png;base64,');
		expect(calls).toEqual([
			'https://example.test/go.css',
			'https://example.test/v2/go.css',
			'https://example.test/img/bg.png',
		]);
	});

	it('gives up on a redirect loop after the hop limit', async () => {
		let count = 0;
		const fetcher: AssetFetcher = async () => {
			count++;
			return new Response(null, { status: 302, headers: { location: '/loop' } });
		};
		const out = await inlineAssets('<img src="/loop">', PAGE_URL, { fetcher });
		expect(count).toBe(6);
		expect(out.inlined).toBe(0);
		expect(out.skipped).toBe(1);
	});

	it('skips a stylesheet whose body cannot fit the total cap and keeps the link', async () => {
		const longCss = '.a{color:red}'.repeat(100);
		const { fetcher } = fakeFetcher({
			'https://example.test/x.css': { type: 'text/css', body: longCss },
		});
		const html = '<link rel="stylesheet" href="/x.css"><p>hi</p>';
		const maxTotalBytes = new TextEncoder().encode(html).byteLength + 74;
		const out = await inlineAssets(html, PAGE_URL, { fetcher, maxTotalBytes });
		expect(out.inlined).toBe(0);
		expect(out.skipped).toBe(1);
		expect(out.html).toBe(html);
		expect(new TextEncoder().encode(out.html).byteLength).toBeLessThanOrEqual(maxTotalBytes);
	});

	it('rolls back a stylesheet whose inlined CSS images would overflow the total cap', async () => {
		const { fetcher } = fakeFetcher({
			'https://example.test/x.css': { type: 'text/css', body: '.a{background:url(/big.png)}' },
			'https://example.test/big.png': { type: 'image/png', body: PNG },
		});
		const html = '<link rel="stylesheet" href="/x.css"><p>hi</p>';
		const maxTotalBytes = new TextEncoder().encode(html).byteLength + 20;
		const out = await inlineAssets(html, PAGE_URL, { fetcher, maxTotalBytes });
		expect(out.inlined).toBe(0);
		expect(out.skipped).toBe(1);
		expect(out.html).toBe(html);
		expect(new TextEncoder().encode(out.html).byteLength).toBeLessThanOrEqual(maxTotalBytes);
	});

	it('stops fetching once the overall inline deadline is spent', async () => {
		const { fetcher, calls } = fakeFetcher({
			'https://example.test/a.png': { type: 'image/png', body: PNG },
		});
		const out = await inlineAssets('<img src="/a.png">', PAGE_URL, {
			fetcher,
			deadlineMs: 0,
			now: () => 1000,
		});
		expect(calls).toEqual([]);
		expect(out.inlined).toBe(0);
		expect(out.skipped).toBe(1);
	});

	it('honours <base href> for relative assets', async () => {
		const { fetcher } = fakeFetcher({
			'https://cdn.test/assets/pic.jpg': { type: 'image/jpeg', body: JPEG },
		});
		const out = await inlineAssets(
			'<head><base href="https://cdn.test/assets/"></head><img src="pic.jpg">',
			PAGE_URL,
			{fetcher},
		);
		expect(out.inlined).toBe(1);
		expect(out.html).toContain('src="data:image/jpeg;base64,');
	});

	it('is a no-op on already-inlined HTML', async () => {
		const { fetcher, calls } = fakeFetcher({});
		const html = '<p>ok</p><img src="data:image/png;base64,AAAA"><style>.a{background:url(data:image/png;base64,AAAA)}</style>';
		const out = await inlineAssets(html, PAGE_URL, { fetcher });
		expect(out.html).toBe(html);
		expect(out.inlined).toBe(0);
		expect(out.skipped).toBe(0);
		expect(calls).toEqual([]);
	});

	it('leaves malformed HTML inert, unchanged and does not throw', async () => {
		const { fetcher } = fakeFetcher({});
		const probes = [
			'<img src="/a.png" alt="a>b" onerror="x">',
			'<link rel="stylesheet" href="/x.css" media="unclosed',
			'<style>.a{background:url("/g.png")',
			'</style><script>alert(1)</script>',
			'<img src=x" onerror=alert(1)>',
			'<img src="/a.png"',
			'<link rel=stylesheet href=/x.css><img src=/a.png>',
		];
		for (const probe of probes) {
			const sanitized = stripActiveContent(probe);
			const out = await inlineAssets(sanitized, PAGE_URL, { fetcher });
			expect(typeof out.html, probe).toBe('string');
			expect(out.html, probe).not.toContain('onerror');
			expect(out.html, probe).not.toContain('alert(1)');
			expect(out.html, probe).not.toContain('<script');
		}
	});
});
