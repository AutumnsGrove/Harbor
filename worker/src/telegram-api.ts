import type { Env } from './types';

// The three Bot API calls the door makes. Each is best-effort or explicit about
// failing, because the webhook must answer Telegram with a 200 whatever happens
// here: any other status makes Telegram retry the same update.

/** The effective Bot API download ceiling (not our own 25 MB upload cap). */
export const TELEGRAM_FILE_LIMIT_BYTES = 20 * 1024 * 1024;

const api = (env: Env, method: string) => `https://api.telegram.org/bot${env.TELEGRAM_BOT_TOKEN}/${method}`;

/** Best-effort: the reply is feedback on the gesture, never a reason to lose the save. */
export function reply(env: Env, chatId: number, text: string): Promise<unknown> {
	if (!env.TELEGRAM_BOT_TOKEN) return Promise.resolve();
	return fetch(api(env, 'sendMessage'), {
		method: 'POST',
		headers: { 'content-type': 'application/json' },
		body: JSON.stringify({ chat_id: chatId, text }),
	}).catch(() => undefined);
}

/** Resolve a file id to a downloadable path, or null if Telegram will not say. */
export async function getFile(env: Env, fileId: string): Promise<{ path: string; size: number | null } | null> {
	if (!env.TELEGRAM_BOT_TOKEN) return null;
	try {
		const res = await fetch(`${api(env, 'getFile')}?file_id=${encodeURIComponent(fileId)}`);
		if (!res.ok) return null;
		const body = (await res.json()) as { ok?: boolean; result?: { file_path?: unknown; file_size?: unknown } };
		const path = body.result?.file_path;
		if (!body.ok || typeof path !== 'string' || !path) return null;
		const size = body.result?.file_size;
		return { path, size: typeof size === 'number' ? size : null };
	} catch {
		return null;
	}
}

export type Download = { ok: true; bytes: ArrayBuffer } | { ok: false; reason: 'too-large' | 'failed' };

/**
 * Download a file whole. Held in memory rather than streamed: R2 needs a known
 * length, the ceiling is 20 MB, and the byte count that matters is the one that
 * arrived, not the one Telegram announced.
 */
export async function download(env: Env, path: string): Promise<Download> {
	try {
		const res = await fetch(`https://api.telegram.org/file/bot${env.TELEGRAM_BOT_TOKEN}/${path}`);
		if (!res.ok) return { ok: false, reason: 'failed' };
		const declared = Number(res.headers.get('content-length') ?? 0);
		if (declared > TELEGRAM_FILE_LIMIT_BYTES) {
			await res.body?.cancel().catch(() => undefined);
			return { ok: false, reason: 'too-large' };
		}
		const bytes = await res.arrayBuffer();
		if (bytes.byteLength > TELEGRAM_FILE_LIMIT_BYTES) return { ok: false, reason: 'too-large' };
		return { ok: true, bytes };
	} catch {
		return { ok: false, reason: 'failed' };
	}
}
