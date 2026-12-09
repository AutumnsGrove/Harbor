import fc from 'fast-check';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ROUTE_SCOPES } from '../src/index';
import { call, env, resetAll, seedTokens, TOKENS } from './helpers';

const OWNER = 4242;
const SECRET = { 'x-telegram-bot-api-secret-token': TOKENS.telegram };

function textUpdate(updateId: number, text: string, from = OWNER) {
	return {
		update_id: updateId,
		message: { message_id: updateId * 10, from: { id: from }, chat: { id: from, type: 'private' }, date: 1, text },
	};
}

function hook(update: unknown, headers: Record<string, string> = SECRET) {
	return call('POST', '/telegram/webhook', { body: typeof update === 'string' ? update : JSON.stringify(update), headers });
}

async function count(table: string): Promise<number> {
	return (await env.DB.prepare(`SELECT COUNT(*) AS n FROM ${table}`).first<{ n: number }>())!.n;
}

let sent: { url: string; body: { chat_id: number; text: string } }[];

beforeEach(async () => {
	await resetAll();
	await seedTokens();
	sent = [];
	vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
		sent.push({ url: String(input), body: JSON.parse(String(init?.body ?? '{}')) });
		return new Response('{"ok":true}');
	});
});

afterEach(() => vi.restoreAllMocks());

describe('telegram webhook: who gets in', () => {
	it('is declared in the route table, with its own auth rather than a bearer scope', () => {
		expect(ROUTE_SCOPES.get('POST /telegram/webhook')).toBe('none');
	});

	it('rejects a missing or wrong secret with 401 and writes nothing', async () => {
		const none = await hook(textUpdate(1, 'hello'), {});
		const wrong = await hook(textUpdate(2, 'hello'), { 'x-telegram-bot-api-secret-token': 'nope' });
		expect(none.res.status).toBe(401);
		expect(wrong.res.status).toBe(401);
		expect(wrong.text).toBe(none.text);
		expect(await count('jobs')).toBe(0);
		expect(await count('telegram_updates')).toBe(0);
		expect(sent).toEqual([]);
	});

	it('rejects a revoked telegram token', async () => {
		await env.DB.prepare("UPDATE tokens SET revoked_at = 1 WHERE id = 'telegram'").run();
		expect((await hook(textUpdate(1, 'hello'))).res.status).toBe(401);
		expect(await count('jobs')).toBe(0);
	});

	it('does not accept another door or the potato credential as the secret', async () => {
		for (const secret of [TOKENS.shortcut, TOKENS.potato]) {
			const r = await hook(textUpdate(1, 'hello'), { 'x-telegram-bot-api-secret-token': secret });
			expect(r.res.status).toBe(401);
		}
	});

	it('drops a stranger with a bare 200: no job, no reply, no D1 write at all', async () => {
		const before = await env.DB.prepare("SELECT last_seen_at FROM tokens WHERE id = 'telegram'").first<{ last_seen_at: number | null }>();
		const r = await hook(textUpdate(1, 'hello', 999));
		expect(r.res.status).toBe(200);
		expect(await count('jobs')).toBe(0);
		expect(await count('telegram_updates')).toBe(0);
		expect(sent).toEqual([]);
		const after = await env.DB.prepare("SELECT last_seen_at FROM tokens WHERE id = 'telegram'").first<{ last_seen_at: number | null }>();
		expect(after?.last_seen_at).toBe(before?.last_seen_at);
	});

	it('answers nobody when no owner is configured', async () => {
		const r = await call('POST', '/telegram/webhook', {
			body: JSON.stringify(textUpdate(1, 'hello')),
			headers: SECRET,
			env: { ...env, TELEGRAM_OWNER_ID: undefined } as unknown as typeof env,
		});
		expect(r.res.status).toBe(200);
		expect(await count('jobs')).toBe(0);
	});
});

describe('telegram webhook: what it saves', () => {
	it('turns a link into a link job with source telegram', async () => {
		const r = await hook(textUpdate(1, 'https://example.com/a'));
		expect(r.res.status).toBe(200);
		const job = await env.DB.prepare('SELECT * FROM jobs').first<Record<string, unknown>>();
		expect(job).toMatchObject({ source: 'telegram', kind: 'link', link: 'https://example.com/a', note: null, status: 'queued' });
		expect(JSON.parse(job!.payload_json as string)).toMatchObject({ chat_id: OWNER, message_id: 10, update_id: 1 });
	});

	it('keeps the surrounding text as the note on a link', async () => {
		await hook(textUpdate(1, 'read this later https://example.com/b it is good'));
		const job = await env.DB.prepare('SELECT * FROM jobs').first<Record<string, unknown>>();
		expect(job).toMatchObject({ kind: 'link', link: 'https://example.com/b', note: 'read this later https://example.com/b it is good' });
	});

	it('turns text with no url into a note', async () => {
		await hook(textUpdate(1, 'remember the milk'));
		const job = await env.DB.prepare('SELECT * FROM jobs').first<Record<string, unknown>>();
		expect(job).toMatchObject({ source: 'telegram', kind: 'note', link: null, note: 'remember the milk' });
	});

	it('replies once with a short confirmation', async () => {
		await hook(textUpdate(1, 'remember the milk'));
		expect(sent).toHaveLength(1);
		expect(sent[0]!.url).toBe('https://api.telegram.org/botbot-token-for-tests/sendMessage');
		expect(sent[0]!.body).toMatchObject({ chat_id: OWNER, text: 'saved' });
	});

	it('still saves when the reply cannot be sent', async () => {
		vi.spyOn(globalThis, 'fetch').mockRejectedValue(new Error('offline'));
		expect((await hook(textUpdate(1, 'https://example.com/c'))).res.status).toBe(200);
		expect(await count('jobs')).toBe(1);
	});

	it('records last seen for the telegram door once the owner is confirmed', async () => {
		await hook(textUpdate(1, 'hello'));
		const row = await env.DB.prepare("SELECT last_seen_at FROM tokens WHERE id = 'telegram'").first<{ last_seen_at: number | null }>();
		expect(row?.last_seen_at).not.toBeNull();
	});
});

describe('telegram webhook: retries', () => {
	it('creates one job however many times the same update arrives', async () => {
		const update = textUpdate(7, 'https://example.com/once');
		for (let i = 0; i < 3; i++) expect((await hook(update)).res.status).toBe(200);
		expect(await count('jobs')).toBe(1);
		expect(await count('telegram_updates')).toBe(1);
		expect(sent).toHaveLength(1);
	});

	it('creates one job when the same update arrives concurrently', async () => {
		const update = textUpdate(8, 'https://example.com/race');
		const results = await Promise.all([hook(update), hook(update), hook(update)]);
		expect(results.map((r) => r.res.status)).toEqual([200, 200, 200]);
		expect(await count('jobs')).toBe(1);
	});

	it('treats different update ids as different saves', async () => {
		await hook(textUpdate(1, 'one'));
		await hook(textUpdate(2, 'two'));
		expect(await count('jobs')).toBe(2);
	});
});

describe('telegram webhook: whatever Telegram sends', () => {
	it('answers 400 to malformed json, and 413 to an oversized body, with nothing written', async () => {
		expect((await hook('{not json')).res.status).toBe(400);
		expect((await hook('x'.repeat(200 * 1024))).res.status).toBe(413);
		expect(await count('jobs')).toBe(0);
	});

	it('ignores update types it does not handle with a 200 and no side effects', async () => {
		const unknown = [
			{ update_id: 1, edited_message: textUpdate(1, 'x').message },
			{ update_id: 2, callback_query: { id: 'a', from: { id: OWNER } } },
			{ update_id: 3, my_chat_member: {} },
			{ update_id: 4, message: { message_id: 1, from: { id: OWNER }, chat: { id: OWNER }, sticker: {} } },
			{},
			[],
			'a string',
			42,
			null,
		];
		for (const u of unknown) expect((await hook(JSON.stringify(u))).res.status).toBe(200);
		expect(await count('jobs')).toBe(0);
		expect(sent).toEqual([]);
	});

	it('FuzzTelegramUpdate: generated updates never 500 and never 500', async () => {
		const id = fc.oneof(fc.integer({ min: -5, max: 10 }), fc.constant(OWNER), fc.string(), fc.constant(null));
		const message = fc.record(
			{
				message_id: fc.oneof(fc.integer(), fc.string(), fc.constant(null)),
				from: fc.oneof(fc.record({ id }, { requiredKeys: [] }), fc.jsonValue()),
				chat: fc.oneof(fc.record({ id, type: fc.string() }, { requiredKeys: [] }), fc.jsonValue()),
				text: fc.oneof(fc.string(), fc.jsonValue()),
				caption: fc.oneof(fc.string(), fc.jsonValue()),
				photo: fc.jsonValue(),
				document: fc.jsonValue(),
				media_group_id: fc.oneof(fc.string(), fc.jsonValue()),
			},
			{ requiredKeys: [] },
		);
		const update = fc.oneof(
			fc.record({ update_id: fc.oneof(fc.integer(), fc.string(), fc.jsonValue()), message }, { requiredKeys: [] }),
			fc.jsonValue(),
		);
		await fc.assert(
			fc.asyncProperty(update, async (u) => {
				const r = await hook(JSON.stringify(u));
				expect(r.res.status).toBeLessThan(500);
				expect([200, 400]).toContain(r.res.status);
				return true;
			}),
			{ numRuns: 60 },
		);
	});
});

describe('telegram webhook: links in prose', () => {
	it('saves the link without the punctuation the sentence put after it', async () => {
		await hook(textUpdate(1, 'read this https://example.com/a., it is good'));
		await hook(textUpdate(2, 'see (https://example.com/b).'));
		await hook(textUpdate(3, 'https://en.wikipedia.org/wiki/Go_(language)'));
		const { results } = await env.DB.prepare('SELECT link FROM jobs ORDER BY created_at, rowid').all<{ link: string }>();
		expect(results.map((r) => r.link)).toEqual([
			'https://example.com/a',
			'https://example.com/b',
			'https://en.wikipedia.org/wiki/Go_(language)',
		]);
	});
});

describe('telegram webhook: a bare paste stays bare', () => {
	it('adds no note to a message that is only a link, with or without trailing punctuation', async () => {
		await hook(textUpdate(1, 'https://example.com/a'));
		await hook(textUpdate(2, 'https://example.com/b.'));
		await hook(textUpdate(3, 'https://example.com/c) '));
		const { results } = await env.DB.prepare('SELECT link, note FROM jobs ORDER BY created_at, rowid').all<{ link: string; note: string | null }>();
		expect(results).toEqual([
			{ link: 'https://example.com/a', note: null },
			{ link: 'https://example.com/b', note: null },
			{ link: 'https://example.com/c', note: null },
		]);
	});
});
