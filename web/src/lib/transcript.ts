// The item page's transcript helpers: paragraph timestamps the server stores as
// `[m:ss] ` markers at paragraph starts, find-in-transcript matching, and the
// link that opens the video at a timestamp.

export type TranscriptParagraph = {
	/** Seconds into the video, when the paragraph carried a timestamp. */
	at: number | null;
	/** The timestamp as the server wrote it: m:ss or h:mm:ss. */
	label: string;
	text: string;
};

// [m:ss] or [h:mm:ss] at the start of a paragraph.
const STAMP = /^\[(?:(\d+):)?(\d+):(\d{2})\]\s*/;

export function parseTranscript(text: string): TranscriptParagraph[] {
	const out: TranscriptParagraph[] = [];
	for (const raw of text.split(/\n{2,}/)) {
		const trimmed = raw.trim();
		if (!trimmed) continue;
		const match = trimmed.match(STAMP);
		if (!match) {
			out.push({ at: null, label: '', text: trimmed });
			continue;
		}
		const hours = match[1] ? Number(match[1]) : 0;
		const minutes = Number(match[2]);
		const seconds = Number(match[3]);
		out.push({
			at: hours * 3600 + minutes * 60 + seconds,
			label: match[1] ? `${match[1]}:${match[2]}:${match[3]}` : `${match[2]}:${match[3]}`,
			text: trimmed.slice(match[0].length)
		});
	}
	return out;
}

export type Segment = { text: string; hit: boolean };

/**
 * Splits text into plain and matched pieces for a case-insensitive search.
 * Matched with a case-insensitive RegExp over the original string, so offsets
 * index `text` directly: lowercasing is not length-preserving (İ → i̇), and a
 * slice found in a folded copy would mark the wrong characters.
 */
export function highlightSegments(text: string, query: string): Segment[] {
	const needle = query.trim();
	if (!needle) return [{ text, hit: false }];
	const pattern = new RegExp(escapeRegExp(needle), 'gi');
	const out: Segment[] = [];
	let last = 0;
	for (const match of text.matchAll(pattern)) {
		const at = match.index ?? 0;
		if (match[0].length === 0) continue;
		if (at > last) out.push({ text: text.slice(last, at), hit: false });
		out.push({ text: match[0], hit: true });
		last = at + match[0].length;
	}
	if (last < text.length) out.push({ text: text.slice(last), hit: false });
	return out.length > 0 ? out : [{ text, hit: false }];
}

function escapeRegExp(value: string): string {
	return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

/**
 * The video at a timestamp, for the site that understands `t=` — YouTube watch
 * and youtu.be links. Anything else returns null and the stamp stays plain text.
 */
export function watchLink(url: string | null | undefined, seconds: number): string | null {
	if (!url || !Number.isFinite(seconds)) return null;
	let parsed: URL;
	try {
		parsed = new URL(url);
	} catch {
		return null;
	}
	const host = parsed.hostname.toLowerCase();
	const youtube = host === 'youtu.be' || host === 'youtube.com' || host.endsWith('.youtube.com');
	if (!youtube) return null;
	parsed.searchParams.set('t', `${Math.max(0, Math.floor(seconds))}s`);
	return parsed.toString();
}
