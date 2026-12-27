// Single-file archive inlining (design.md §11, plans/11).
//
// The Browser Rendering session snapshots the page's DOM; external stylesheets
// and images would still point at the live web and break the moment a page is
// opened standalone or goes away. This pass runs on the already-sanitised HTML
// (after `stripActiveContent`): stylesheet <link>s become <style> blocks, <img>
// elements and CSS url() images become data URIs. Every asset is fetched by the
// Worker itself, never by holding the Browser Rendering session open (browser
// time is the scarce budget).
//
// Rules, all recorded in constants.ts and tests:
// - Asset URLs resolve against the page URL (and <base href> when present);
//   private/loopback/non-http(s) URLs are refused with the same guard as /render,
//   and redirects are followed manually (max 5 hops) checking each Location
//   with that guard before the next request. CSS url()s resolve against the
//   stylesheet's final URL after redirects.
// - A per-asset cap (ARCHIVE_ASSET_MAX_BYTES = 200 KiB) applies before the body
//   is read past the cap; bigger assets are skipped and the original reference
//   is left in place.
// - The finished HTML stays under ARCHIVE_HTML_MAX_BYTES (20 MB); once the
//   remaining room cannot hold the next inline, that asset is skipped.
// - Fonts are skipped (CSS font URLs), and so are non-image CSS URLs.
// - Every skipped reference increments the returned `skipped` count; the route
//   logs `{inlined, skipped}` per render.
// - Inlined CSS cannot close the <style> it lives in (`</style` is escaped) and
//   scripts are never re-introduced: no new tags are created from asset bodies.
// No new dependency is used; the whole inliner ships in a few KiB of the Worker
// bundle.

import {
	ARCHIVE_ASSET_MAX_BYTES,
	ARCHIVE_HTML_MAX_BYTES,
	ARCHIVE_INLINE_DEADLINE_MS,
	ARCHIVE_INLINE_TIMEOUT_MS,
} from './constants';
import { findTagEnd } from './html';
import { isRenderableURL } from './urls';

export type AssetFetcher = (url: string, init: RequestInit) => Promise<Response>;

export interface InlineOptions {
	fetcher?: AssetFetcher;
	maxAssetBytes?: number;
	maxTotalBytes?: number;
	assetTimeoutMs?: number;
	deadlineMs?: number;
	now?: () => number;
}

export interface InlineResult {
	html: string;
	inlined: number;
	skipped: number;
}

const ASSET_HEADERS = { accept: '*/*', 'user-agent': 'HarborArchive/0.1' };
const FONT_PATH = /\.(woff2?|ttf|otf|eot|sfnt)$/i;
const CSS_URL = /url\(\s*(?:"([^"]*)"|'([^']*)'|([^)'"\s]+))\s*\)/gi;
const STYLE_ATTRS_SKIPPED = new Set(['rel', 'href', 'integrity', 'crossorigin', 'as', 'fetchpriority']);
const MAX_ASSET_REDIRECTS = 5;

const encoder = new TextEncoder();

function utf8Len(value: string): number {
	return encoder.encode(value).byteLength;
}

function decodeEntities(value: string): string {
	const named: Record<string, string> = {
		amp: '&',
		quot: '"',
		apos: "'",
		lt: '<',
		gt: '>',
		nbsp: '\u00a0',
	};
	return value.replace(/&(#x[0-9a-f]+|#\d+|[a-z]+);?/gi, (match, body: string) => {
		if (body[0] === '#') {
			const hex = body[1] === 'x' || body[1] === 'X';
			const cp = parseInt(body.slice(hex ? 2 : 1), hex ? 16 : 10);
			if (!Number.isFinite(cp) || cp < 0 || cp > 0x10ffff) return match;
			try {
				return String.fromCodePoint(cp);
			} catch {
				return match;
			}
		}
		const replacement = named[body.toLowerCase()];
		return replacement ?? match;
	});
}

interface AttrSpan {
	name: string;
	rawStart: number;
	rawEnd: number;
	value: string | null;
}

interface ParsedTag {
	name: string;
	closing: boolean;
	attrs: AttrSpan[];
}

/** Parse a single `raw` tag (including `<` and `>`) into its attributes. */
function parseTag(raw: string): ParsedTag | null {
	let i = 1;
	const closing = raw[1] === '/';
	if (closing) i++;
	const nameStart = i;
	while (i < raw.length && /[a-z0-9:-]/i.test(raw[i]!)) i++;
	if (i === nameStart) return null;
	const name = raw.slice(nameStart, i).toLowerCase();
	const end = raw.length - 1; // index of '>'
	const attrs: AttrSpan[] = [];
	while (i < end) {
		while (i < end && /\s/.test(raw[i]!)) i++;
		if (i >= end) break;
		if (raw[i] === '/') {
			i++;
			continue;
		}
		const attrStart = i;
		while (i < end && !/[\s"'>/=]/.test(raw[i]!)) i++;
		if (i === attrStart) return null;
		const attrName = raw.slice(attrStart, i).toLowerCase();
		while (i < end && /\s/.test(raw[i]!)) i++;
		let value: string | null = null;
		if (raw[i] === '=') {
			i++;
			while (i < end && /\s/.test(raw[i]!)) i++;
			if (i >= end) return null;
			const quote = raw[i]!;
			if (quote === '"' || quote === "'") {
				i++;
				const valueStart = i;
				while (i < end && raw[i] !== quote) i++;
				if (i >= end) return null;
				value = raw.slice(valueStart, i);
				i++;
			} else {
				const valueStart = i;
				while (i < end && !/\s/.test(raw[i]!)) i++;
				value = raw.slice(valueStart, i);
			}
		}
		attrs.push({ name: attrName, rawStart: attrStart, rawEnd: i, value });
	}
	return { name, closing, attrs };
}

function attrValue(tag: ParsedTag, name: string): string | null {
	const attr = tag.attrs.find((a) => a.name === name);
	if (!attr || attr.value === null) return null;
	return decodeEntities(attr.value);
}

function hasAttr(tag: ParsedTag, name: string): boolean {
	return tag.attrs.some((a) => a.name === name);
}

function isInlineableRef(ref: string): boolean {
	const value = ref.trim();
	if (!value || value.startsWith('#')) return false;
	if (/^data:/i.test(value)) return false;
	if (/^[a-z][a-z0-9+.-]*:/i.test(value) && !/^https?:/i.test(value)) return false;
	return true;
}

function resolveRef(ref: string, base: string): string | null {
	try {
		const url = new URL(ref.trim(), base);
		if (url.protocol !== 'http:' && url.protocol !== 'https:') return null;
		return url.href;
	} catch {
		return null;
	}
}

function isFontURL(url: string): boolean {
	try {
		return FONT_PATH.test(new URL(url).pathname);
	} catch {
		return true;
	}
}

type AssetOutcome =
	| { ok: true; bytes: Uint8Array; mime: string; finalUrl: string }
	| { ok: false; reason: string };

interface Context {
	fetcher: AssetFetcher;
	cache: Map<string, Promise<AssetOutcome>>;
	maxAssetBytes: number;
	assetTimeoutMs: number;
	deadline: number;
	now: () => number;
	remaining: number;
	inlined: number;
	skipped: number;
}

function base64Of(bytes: Uint8Array): string {
	let binary = '';
	const chunk = 0x2000;
	for (let i = 0; i < bytes.length; i += chunk) {
		binary += String.fromCharCode(...bytes.subarray(i, i + chunk));
	}
	return btoa(binary);
}

function sniffImage(bytes: Uint8Array): string | null {
	if (bytes.length >= 3 && bytes[0] === 0xff && bytes[1] === 0xd8 && bytes[2] === 0xff) return 'image/jpeg';
	if (
		bytes.length >= 8 &&
		bytes[0] === 0x89 &&
		bytes[1] === 0x50 &&
		bytes[2] === 0x4e &&
		bytes[3] === 0x47 &&
		bytes[4] === 0x0d &&
		bytes[5] === 0x0a &&
		bytes[6] === 0x1a &&
		bytes[7] === 0x0a
	) {
		return 'image/png';
	}
	if (bytes.length >= 4 && bytes[0] === 0x47 && bytes[1] === 0x49 && bytes[2] === 0x46 && bytes[3] === 0x38) {
		return 'image/gif';
	}
	if (
		bytes.length >= 12 &&
		bytes[0] === 0x52 &&
		bytes[1] === 0x49 &&
		bytes[2] === 0x46 &&
		bytes[3] === 0x46 &&
		bytes[8] === 0x57 &&
		bytes[9] === 0x45 &&
		bytes[10] === 0x42 &&
		bytes[11] === 0x50
	) {
		return 'image/webp';
	}
	return null;
}

async function readCapped(res: Response, cap: number): Promise<Uint8Array | null> {
	if (!res.body) {
		const buf = new Uint8Array(await res.arrayBuffer());
		return buf.byteLength > cap ? null : buf;
	}
	const reader = res.body.getReader();
	const chunks: Uint8Array[] = [];
	let total = 0;
	try {
		for (;;) {
			const { done, value } = await reader.read();
			if (done) break;
			if (!value) continue;
			total += value.byteLength;
			if (total > cap) {
				await reader.cancel().catch(() => undefined);
				return null;
			}
			chunks.push(value);
		}
	} catch (err) {
		await reader.cancel().catch(() => undefined);
		throw err;
	}
	const out = new Uint8Array(total);
	let offset = 0;
	for (const chunk of chunks) {
		out.set(chunk, offset);
		offset += chunk.byteLength;
	}
	return out;
}

async function performFetch(ctx: Context, startUrl: string, signal: AbortSignal): Promise<AssetOutcome> {
	let current = startUrl;
	for (let hop = 0; hop <= MAX_ASSET_REDIRECTS; hop++) {
		if (!isRenderableURL(current)) return { ok: false, reason: 'asset url is not public' };
		const res = await ctx.fetcher(current, { signal, headers: ASSET_HEADERS, redirect: 'manual' });
		if (res.status >= 300 && res.status < 400) {
			const location = res.headers.get('location');
			await res.body?.cancel().catch(() => undefined);
			if (!location) return { ok: false, reason: `http ${res.status} without location` };
			if (hop === MAX_ASSET_REDIRECTS) return { ok: false, reason: 'too many redirects' };
			const next = resolveRef(location, current);
			if (!next || !isRenderableURL(next)) return { ok: false, reason: 'redirect left the public web' };
			current = next;
			continue;
		}
		if (res.status < 200 || res.status >= 300) return { ok: false, reason: `http ${res.status}` };
		const bytes = await readCapped(res, ctx.maxAssetBytes);
		if (bytes === null) return { ok: false, reason: 'over the per-asset cap' };
		const mime = (res.headers.get('content-type') ?? '')
			.split(';')[0]!
			.trim()
			.toLowerCase();
		return { ok: true, bytes, mime, finalUrl: current };
	}
	return { ok: false, reason: 'too many redirects' };
}

async function fetchOnce(ctx: Context, url: string): Promise<AssetOutcome> {
	const left = ctx.deadline - ctx.now();
	if (left <= 0) return { ok: false, reason: 'inline deadline spent' };
	const timeoutMs = Math.max(1, Math.min(ctx.assetTimeoutMs, left));
	const controller = new AbortController();
	let timer: ReturnType<typeof setTimeout> | undefined;
	try {
		return await Promise.race([
			performFetch(ctx, url, controller.signal),
			new Promise<never>((_, reject) => {
				timer = setTimeout(() => {
					controller.abort();
					reject(new Error('asset timed out'));
				}, timeoutMs);
			}),
		]);
	} catch (err) {
		return { ok: false, reason: err instanceof Error ? err.message : 'fetch failed' };
	} finally {
		if (timer !== undefined) clearTimeout(timer);
	}
}

function getAsset(ctx: Context, url: string): Promise<AssetOutcome> {
	let pending = ctx.cache.get(url);
	if (!pending) {
		pending = fetchOnce(ctx, url);
		ctx.cache.set(url, pending);
	}
	return pending;
}

async function embedResolvedImage(ctx: Context, url: string): Promise<string | null> {
	const outcome = await getAsset(ctx, url);
	if (!outcome.ok) {
		ctx.skipped++;
		return null;
	}
	let mime = /^image\/[a-z0-9][a-z0-9.+-]*$/i.test(outcome.mime) ? outcome.mime : null;
	if (!mime) mime = sniffImage(outcome.bytes);
	if (!mime) {
		ctx.skipped++;
		return null;
	}
	return `data:${mime};base64,${base64Of(outcome.bytes)}`;
}

async function embedImage(ctx: Context, ref: string, base: string): Promise<string | null> {
	const url = resolveRef(ref, base);
	if (!url || !isRenderableURL(url)) {
		ctx.skipped++;
		return null;
	}
	return embedResolvedImage(ctx, url);
}

async function transformCss(ctx: Context, css: string, cssBase: string): Promise<string> {
	let out = '';
	let last = 0;
	CSS_URL.lastIndex = 0;
	let match: RegExpExecArray | null;
	while ((match = CSS_URL.exec(css)) !== null) {
		out += css.slice(last, match.index);
		last = CSS_URL.lastIndex;
		const rawUrl = (match[1] ?? match[2] ?? match[3] ?? '').trim();
		const original = match[0];
		if (!isInlineableRef(rawUrl)) {
			out += original;
			continue;
		}
		const url = resolveRef(rawUrl, cssBase);
		if (!url || !isRenderableURL(url)) {
			ctx.skipped++;
			out += original;
			continue;
		}
		if (isFontURL(url)) {
			ctx.skipped++;
			out += original;
			continue;
		}
		const dataUri = await embedResolvedImage(ctx, url);
		if (dataUri === null) {
			out += original;
			continue;
		}
		const replacement = `url("${dataUri}")`;
		const delta = utf8Len(replacement) - utf8Len(original);
		if (delta > ctx.remaining) {
			ctx.skipped++;
			out += original;
			continue;
		}
		ctx.remaining -= delta;
		ctx.inlined++;
		out += replacement;
	}
	out += css.slice(last);
	return out;
}

async function inlineStylesheet(
	ctx: Context,
	tag: ParsedTag,
	raw: string,
	href: string,
	base: string,
): Promise<string | null> {
	const url = resolveRef(href, base);
	if (!url || !isRenderableURL(url)) {
		ctx.skipped++;
		return null;
	}
	const outcome = await getAsset(ctx, url);
	if (!outcome.ok) {
		ctx.skipped++;
		return null;
	}
	const mime = outcome.mime;
	if (mime && mime !== 'text/css' && mime !== 'text/plain') {
		ctx.skipped++;
		return null;
	}
	const keptAttrs = tag.attrs
		.filter((a) => !STYLE_ATTRS_SKIPPED.has(a.name))
		.map((a) => ` ${raw.slice(a.rawStart, a.rawEnd)}`)
		.join('');
	const emptyWrapper = `<style${keptAttrs}></style>`;
	const overhead = utf8Len(emptyWrapper) - utf8Len(raw);
	if (overhead > ctx.remaining) {
		ctx.skipped++;
		return null;
	}
	// Snapshot so a stylesheet that will not fit (body + wrapper + any CSS
	// image growth + </style escapes) leaves the original <link> and does not
	// spend the budget or inflate the inlined count for work that is discarded.
	const before = { remaining: ctx.remaining, inlined: ctx.inlined, skipped: ctx.skipped };
	ctx.remaining -= overhead;
	const css = new TextDecoder().decode(outcome.bytes);
	const transformed = await transformCss(ctx, css, outcome.finalUrl);
	// A stylesheet body must never close the <style> element early; escaping
	// the slash keeps the sequence inert CSS text.
	const escaped = transformed.replace(/<(\/style)/gi, '<\\$1');
	const totalDelta = overhead + utf8Len(escaped);
	if (totalDelta > before.remaining) {
		ctx.remaining = before.remaining;
		ctx.inlined = before.inlined;
		ctx.skipped = before.skipped + 1;
		return null;
	}
	ctx.remaining = before.remaining - totalDelta;
	ctx.inlined++;
	return `<style${keptAttrs}>${escaped}</style>`;
}

function commentEnd(html: string, lt: number): number {
	const after = lt + 4;
	if (html[after] === '>') return after;
	if (html.startsWith('->', after)) return after + 1;
	const close = html.indexOf('-->', after);
	return close === -1 ? -1 : close + 2;
}

/**
 * Inline external stylesheets and images in already-sanitised HTML.
 * Never throws on hostile/malformed markup or failed assets: anything that
 * cannot be embedded is left as the original reference and counted skipped.
 */
export async function inlineAssets(
	html: string,
	pageUrl: string,
	options: InlineOptions = {},
): Promise<InlineResult> {
	const maxTotalBytes = options.maxTotalBytes ?? ARCHIVE_HTML_MAX_BYTES;
	const now = options.now ?? Date.now;
	const ctx: Context = {
		fetcher: options.fetcher ?? ((url, init) => fetch(url, init)),
		cache: new Map(),
		maxAssetBytes: options.maxAssetBytes ?? ARCHIVE_ASSET_MAX_BYTES,
		assetTimeoutMs: options.assetTimeoutMs ?? ARCHIVE_INLINE_TIMEOUT_MS,
		deadline: now() + (options.deadlineMs ?? ARCHIVE_INLINE_DEADLINE_MS),
		now,
		remaining: maxTotalBytes - utf8Len(html),
		inlined: 0,
		skipped: 0,
	};
	let base = pageUrl;
	let out = '';
	let i = 0;
	while (i < html.length) {
		const lt = html.indexOf('<', i);
		if (lt === -1) {
			out += html.slice(i);
			break;
		}
		out += html.slice(i, lt);
		const rest = html.slice(lt);
		if (rest.startsWith('<!--')) {
			const end = commentEnd(html, lt);
			if (end === -1) {
				out += html.slice(lt);
				break;
			}
			out += html.slice(lt, end + 1);
			i = end + 1;
			continue;
		}
		if (!/^<(\/?[a-zA-Z]|!|\?)/.test(rest)) {
			out += '<';
			i = lt + 1;
			continue;
		}
		const end = findTagEnd(html, lt + 1);
		if (end === -1) {
			// Unterminated tag: keep the remainder unchanged (it is already
			// sanitised; the inliner must not guess at a boundary it cannot see).
			out += html.slice(lt);
			break;
		}
		const raw = html.slice(lt, end + 1);
		const tag = parseTag(raw);
		if (!tag || tag.closing) {
			out += raw;
			i = end + 1;
			continue;
		}
		if (tag.name === 'style' || tag.name === 'script' || tag.name === 'textarea' || tag.name === 'title') {
			if (raw.endsWith('/>')) {
				out += raw;
				i = end + 1;
				continue;
			}
			const closeRe = new RegExp(`</${tag.name}\\s*>`, 'ig');
			closeRe.lastIndex = end + 1;
			const close = closeRe.exec(html);
			if (!close) {
				out += html.slice(lt);
				break;
			}
			const body = html.slice(end + 1, close.index);
			const closeText = html.slice(close.index, closeRe.lastIndex);
			if (tag.name === 'style') {
				out += raw + (await transformCss(ctx, body, base)) + closeText;
			} else {
				out += raw + body + closeText;
			}
			i = closeRe.lastIndex;
			continue;
		}
		if (tag.name === 'base') {
			const href = attrValue(tag, 'href');
			if (href) {
				const resolved = resolveRef(href, base);
				if (resolved) base = resolved;
			}
			out += raw;
			i = end + 1;
			continue;
		}
		if (tag.name === 'link') {
			const rel = (attrValue(tag, 'rel') ?? '').toLowerCase().split(/\s+/).filter(Boolean);
			const href = attrValue(tag, 'href');
			if (
				rel.includes('stylesheet') &&
				!rel.includes('alternate') &&
				!hasAttr(tag, 'disabled') &&
				href !== null &&
				isInlineableRef(href)
			) {
				const replacement = await inlineStylesheet(ctx, tag, raw, href, base);
				if (replacement !== null) {
					out += replacement;
					i = end + 1;
					continue;
				}
			}
			out += raw;
			i = end + 1;
			continue;
		}
		if (tag.name === 'img') {
			const src = tag.attrs.find((a) => a.name === 'src');
			if (src && src.value !== null && isInlineableRef(decodeEntities(src.value))) {
				const dataUri = await embedImage(ctx, decodeEntities(src.value), base);
				if (dataUri !== null) {
					const replacement = `${raw.slice(0, src.rawStart)}src="${dataUri}"${raw.slice(src.rawEnd)}`;
					const delta = utf8Len(replacement) - utf8Len(raw);
					if (delta <= ctx.remaining) {
						ctx.remaining -= delta;
						ctx.inlined++;
						out += replacement;
						i = end + 1;
						continue;
					}
					ctx.skipped++;
				}
			}
			out += raw;
			i = end + 1;
			continue;
		}
		out += raw;
		i = end + 1;
	}
	return { html: out, inlined: ctx.inlined, skipped: ctx.skipped };
}
