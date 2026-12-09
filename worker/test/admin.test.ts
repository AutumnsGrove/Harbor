import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { sha256Hex } from '../src/auth';
import { call, env, seedTokens, TOKENS } from './helpers';

const potato = { token: TOKENS.potato };
const save = (token: string) => call('POST', '/save', { token, body: '{"link":"https://example.com/x"}' });

async function rotate(id: string) {
	return call('POST', `/admin/tokens/${id}/rotate`, potato);
}

let webhookCalls: { url: string; body: Record<string, unknown> }[];

beforeEach(async () => {
	await env.DB.batch([env.DB.prepare('DELETE FROM tokens'), env.DB.prepare('DELETE FROM jobs')]);
	await seedTokens();
	webhookCalls = [];
	vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
		webhookCalls.push({ url: String(input), body: JSON.parse(String(init?.body ?? '{}')) });
		return new Response('{"ok":true}');
	});
});
afterEach(() => vi.restoreAllMocks());

describe('GET /admin/tokens', () => {
	it('lists every token without a secret or a hash', async () => {
		const res = await call('GET', '/admin/tokens', potato);
		expect(res.res.status).toBe(200);
		const { tokens } = res.json<{ tokens: Record<string, unknown>[] }>();
		expect(tokens.map((t) => t.id)).toEqual(['potato', 'shortcut', 'telegram']);
		for (const t of tokens) {
			expect(Object.keys(t).sort()).toEqual(['created_at', 'id', 'label', 'last_seen_at', 'revoked_at', 'scope']);
		}
		for (const secret of Object.values(TOKENS)) expect(res.text).not.toContain(secret);
		expect(res.text).not.toMatch(/[0-9a-f]{64}/);
	});
});

describe('POST /admin/tokens/:id/rotate', () => {
	it('returns a new plaintext once; the old token stops working at once and the new one works', async () => {
		expect((await save(TOKENS.shortcut)).res.status).toBe(200);
		const res = await rotate('shortcut');
		const { token } = res.json<{ id: string; token: string }>();
		expect(token).toMatch(/^[A-Za-z0-9_-]{43}$/);
		expect((await save(TOKENS.shortcut)).res.status).toBe(401);
		expect((await save(token)).res.status).toBe(200);
	});

	it('stores only the hash, never the plaintext', async () => {
		const { token } = (await rotate('shortcut')).json<{ token: string }>();
		const row = await env.DB.prepare("SELECT * FROM tokens WHERE id = 'shortcut'").first<Record<string, unknown>>();
		expect(row!.sha256).toBe(await sha256Hex(token));
		expect(JSON.stringify(row)).not.toContain(token);
		expect((await call('GET', '/admin/tokens', potato)).text).not.toContain(token);
	});

	it('mints a different token every time', async () => {
		const a = (await rotate('shortcut')).json<{ token: string }>().token;
		const b = (await rotate('shortcut')).json<{ token: string }>().token;
		expect(a).not.toBe(b);
	});

	it('leaves the other doors and the potato working', async () => {
		await rotate('shortcut');
		expect((await save(TOKENS.telegram)).res.status).toBe(200);
		expect((await call('GET', '/jobs/pending', potato)).res.status).toBe(200);
	});

	it('brings a revoked door back, and creates a door that has no row', async () => {
		await call('POST', '/admin/tokens/shortcut/revoke', potato);
		const { token } = (await rotate('shortcut')).json<{ token: string }>();
		expect((await save(token)).res.status).toBe(200);
		await env.DB.prepare("DELETE FROM tokens WHERE id = 'telegram'").run();
		const fresh = (await rotate('telegram')).json<{ token: string }>().token;
		expect((await save(fresh)).res.status).toBe(200);
	});

	it('points the telegram webhook at the new secret, and the old secret stops being accepted', async () => {
		const res = await rotate('telegram');
		const body = res.json<{ token: string; webhook: string }>();
		expect(body.webhook).toBe('set');
		expect(webhookCalls).toHaveLength(1);
		expect(webhookCalls[0]!.url).toBe('https://api.telegram.org/botbot-token-for-tests/setWebhook');
		expect(webhookCalls[0]!.body).toMatchObject({ url: 'https://harbor.test/telegram/webhook', secret_token: body.token });
		const hook = (secret: string) =>
			call('POST', '/telegram/webhook', { body: '{}', headers: { 'x-telegram-bot-api-secret-token': secret } });
		expect((await hook(TOKENS.telegram)).res.status).toBe(401);
		expect((await hook(body.token)).res.status).toBe(200);
	});

	it('does not touch telegram when a different door rotates', async () => {
		const res = await rotate('shortcut');
		expect(res.json()).not.toHaveProperty('webhook');
		expect(webhookCalls).toEqual([]);
	});

	it('still rotates when telegram cannot be reached, and says so', async () => {
		vi.spyOn(globalThis, 'fetch').mockRejectedValue(new Error('offline'));
		const body = (await rotate('telegram')).json<{ token: string; webhook: string }>();
		expect(body.webhook).toBe('failed');
		expect((await save(body.token)).res.status).toBe(200);
	});

	it('refuses the potato credential and unknown doors without changing anything', async () => {
		const before = await env.DB.prepare('SELECT id, sha256 FROM tokens ORDER BY id').all();
		expect((await rotate('potato')).res.status).toBe(404);
		expect((await rotate('quick')).res.status).toBe(404);
		expect((await call('GET', '/jobs/pending', potato)).res.status).toBe(200);
		expect((await env.DB.prepare('SELECT id, sha256 FROM tokens ORDER BY id').all()).results).toEqual(before.results);
	});
});

describe('POST /admin/tokens/:id/revoke', () => {
	it('revokes one door and leaves the others working', async () => {
		const res = await call('POST', '/admin/tokens/shortcut/revoke', potato);
		expect(res.json()).toEqual({ id: 'shortcut', revoked: true });
		expect((await save(TOKENS.shortcut)).res.status).toBe(401);
		expect((await save(TOKENS.telegram)).res.status).toBe(200);
	});

	it('revoking telegram disables the webhook', async () => {
		await call('POST', '/admin/tokens/telegram/revoke', potato);
		const r = await call('POST', '/telegram/webhook', {
			body: '{}',
			headers: { 'x-telegram-bot-api-secret-token': TOKENS.telegram },
		});
		expect(r.res.status).toBe(401);
	});

	it('is idempotent and keeps the first revoked_at', async () => {
		await call('POST', '/admin/tokens/shortcut/revoke', potato);
		const first = await env.DB.prepare("SELECT revoked_at FROM tokens WHERE id = 'shortcut'").first<{ revoked_at: number }>();
		await new Promise((r) => setTimeout(r, 1100));
		expect((await call('POST', '/admin/tokens/shortcut/revoke', potato)).res.status).toBe(200);
		const second = await env.DB.prepare("SELECT revoked_at FROM tokens WHERE id = 'shortcut'").first<{ revoked_at: number }>();
		expect(second?.revoked_at).toBe(first?.revoked_at);
	});

	it('refuses to revoke the potato credential, and 404s an unknown door', async () => {
		expect((await call('POST', '/admin/tokens/potato/revoke', potato)).res.status).toBe(404);
		expect((await call('POST', '/admin/tokens/nope/revoke', potato)).res.status).toBe(404);
		expect((await call('GET', '/jobs/pending', potato)).res.status).toBe(200);
	});
});

describe('door tokens on /admin', () => {
	it('are a 403 on every route, with nothing changed', async () => {
		const before = await env.DB.prepare('SELECT id, sha256, revoked_at FROM tokens ORDER BY id').all();
		for (const token of [TOKENS.shortcut, TOKENS.telegram]) {
			expect((await call('GET', '/admin/tokens', { token })).res.status).toBe(403);
			expect((await call('POST', '/admin/tokens/shortcut/rotate', { token })).res.status).toBe(403);
			expect((await call('POST', '/admin/tokens/shortcut/revoke', { token })).res.status).toBe(403);
		}
		expect((await call('GET', '/admin/tokens')).res.status).toBe(401);
		expect((await env.DB.prepare('SELECT id, sha256, revoked_at FROM tokens ORDER BY id').all()).results).toEqual(before.results);
		expect(webhookCalls).toEqual([]);
	});
});

describe('the setWebhook call', () => {
	it('carries a timeout so a hung Telegram cannot hold a rotation open', async () => {
		const spy = vi.mocked(globalThis.fetch);
		await rotate('telegram');
		expect(spy.mock.calls[0]?.[1]?.signal).toBeInstanceOf(AbortSignal);
	});
});
