import { sha256Hex } from './auth';
import { API_TIMEOUT_MS } from './telegram-api';
import type { Env } from './types';

// Door-token administration, reachable only with the potato credential (the
// routes are declared scope `potato` in index.ts). The potato never holds a door
// token's plaintext: rotation mints a new one here, returns it exactly once, and
// stores only its sha256, so a database dump is a list of door names, not keys.

/** The doors that can be rotated or revoked. The potato's own credential is not one of them. */
export const DOORS = ['telegram', 'shortcut'] as const;
export type Door = (typeof DOORS)[number];

export const isDoor = (id: string): id is Door => (DOORS as readonly string[]).includes(id);

export interface TokenSummary {
	id: string;
	scope: string;
	label: string;
	last_seen_at: number | null;
	created_at: number;
	revoked_at: number | null;
}

/** Everything about a token except the hash: the shape Settings renders. */
export async function listTokens(env: Env): Promise<TokenSummary[]> {
	const { results } = await env.DB.prepare(
		'SELECT id, scope, label, last_seen_at, created_at, revoked_at FROM tokens ORDER BY id',
	).all<TokenSummary>();
	return results ?? [];
}

/** 256 bits, base64url: also inside the character set Telegram allows for a webhook secret. */
export function mintToken(): string {
	const bytes = crypto.getRandomValues(new Uint8Array(32));
	return btoa(String.fromCharCode(...bytes)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

/**
 * Replace the door's token. The old hash is overwritten in one statement, so the
 * old token stops working at once, and a revoked door comes back live.
 */
export async function rotate(env: Env, door: Door, now: number): Promise<string> {
	const token = mintToken();
	await env.DB.prepare(
		`INSERT INTO tokens (id, scope, sha256, label, created_at) VALUES (?, 'door', ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET sha256 = excluded.sha256, created_at = excluded.created_at,
		   revoked_at = NULL, last_seen_at = NULL`,
	)
		.bind(door, await sha256Hex(token), door, now)
		.run();
	return token;
}

/** Idempotent: a second revoke keeps the first revoked_at. Returns false for a door with no row. */
export async function revoke(env: Env, door: Door, now: number): Promise<boolean> {
	const row = await env.DB.prepare('SELECT 1 AS present FROM tokens WHERE id = ?').bind(door).first();
	if (!row) return false;
	await env.DB.prepare('UPDATE tokens SET revoked_at = COALESCE(revoked_at, ?) WHERE id = ?').bind(now, door).run();
	return true;
}

/**
 * Telegram only learns the new webhook secret if told, so a rotated `telegram`
 * token is pushed with setWebhook. Best-effort and reported: a rotation that
 * cannot reach Telegram has still replaced the secret, and the caller needs to
 * know the bot is not yet delivering.
 */
export async function pointWebhook(env: Env, origin: string, secret: string): Promise<'set' | 'failed' | 'skipped'> {
	if (!env.TELEGRAM_BOT_TOKEN) return 'skipped';
	try {
		const res = await fetch(`https://api.telegram.org/bot${env.TELEGRAM_BOT_TOKEN}/setWebhook`, {
			method: 'POST',
			headers: { 'content-type': 'application/json' },
			body: JSON.stringify({ url: `${origin}/telegram/webhook`, secret_token: secret, allowed_updates: ['message'] }),
			signal: AbortSignal.timeout(API_TIMEOUT_MS),
		});
		return res.ok ? 'set' : 'failed';
	} catch {
		return 'failed';
	}
}
