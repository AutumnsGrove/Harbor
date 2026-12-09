import type { Env } from './types';

// The three Bot API calls the door makes. Each is best-effort or explicit about
// failing, because the webhook must answer Telegram with a 200 whatever happens
// here: any other status makes Telegram retry the same update.

/** The effective Bot API download ceiling (not our own 25 MB upload cap). */
export const TELEGRAM_FILE_LIMIT_BYTES = 20 * 1024 * 1024;

/** Short for the small Bot API calls; the download gets a longer budget. */
export const API_TIMEOUT_MS = 10_000;
export const DOWNLOAD_TIMEOUT_MS = 60_000;

const api = (env: Env, method: string) => `https://api.telegram.org/bot${env.TELEGRAM_BOT_TOKEN}/${method}`;

/** Best-effort: the reply is feedback on the gesture, never a reason to lose the save. */
export function reply(env: Env, chatId: number, text: string): Promise<unknown> {
	if (!env.TELEGRAM_BOT_TOKEN) return Promise.resolve();
	return fetch(api(env, 'sendMessage'), {
		method: 'POST',
		headers: { 'content-type': 'application/json' },
		body: JSON.stringify({ chat_id: chatId, text }),
		signal: AbortSignal.timeout(API_TIMEOUT_MS),
	}).catch(() => undefined);
}

/** Resolve a file id to a downloadable path, or null if Telegram will not say. */
export async function getFile(env: Env, fileId: string): Promise<{ path: string; size: number | null } | null> {
	if (!env.TELEGRAM_BOT_TOKEN) return null;
	try {
		const res = await fetch(`${api(env, 'getFile')}?file_id=${encodeURIComponent(fileId)}`, {
			signal: AbortSignal.timeout(API_TIMEOUT_MS),
		});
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

/**
 * Read a stream with a hard cap, cancelling the moment it is passed, so memory is
 * bounded by the limit whatever Content-Length said. Null means it was over.
 */
async function readCapped(stream: ReadableStream<Uint8Array>, cap: number): Promise<Uint8Array | null> {
	const reader = stream.getReader();
	const chunks: Uint8Array[] = [];
	let total = 0;
	for (;;) {
		const { done, value } = await reader.read();
		if (done) break;
		total += value.byteLength;
		if (total > cap) {
			await reader.cancel().catch(() => undefined);
			return null;
		}
		chunks.push(value);
	}
	const out = new Uint8Array(total);
	let offset = 0;
	for (const chunk of chunks) {
		out.set(chunk, offset);
		offset += chunk.byteLength;
	}
	return out;
}

export type Download = { ok: true; bytes: ArrayBuffer } | { ok: false; reason: 'too-large' | 'failed' };

/**
 * Download a file whole. Held in memory rather than streamed: R2 needs a known
 * length, the ceiling is 20 MB, and the byte count that matters is the one that
 * arrived, not the one Telegram announced.
 */
export async function download(env: Env, path: string): Promise<Download> {
	try {
		const res = await fetch(`https://api.telegram.org/file/bot${env.TELEGRAM_BOT_TOKEN}/${path}`, {
			signal: AbortSignal.timeout(DOWNLOAD_TIMEOUT_MS),
		});
		if (!res.ok) return { ok: false, reason: 'failed' };
		const declared = Number(res.headers.get('content-length') ?? 0);
		if (declared > TELEGRAM_FILE_LIMIT_BYTES) {
			await res.body?.cancel().catch(() => undefined);
			return { ok: false, reason: 'too-large' };
		}
		const bytes = res.body ? await readCapped(res.body, TELEGRAM_FILE_LIMIT_BYTES) : new Uint8Array(0);
		if (bytes === null) return { ok: false, reason: 'too-large' };
		return { ok: true, bytes: bytes.buffer as ArrayBuffer };
	} catch {
		return { ok: false, reason: 'failed' };
	}
}
