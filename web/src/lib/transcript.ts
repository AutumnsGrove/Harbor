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

/** Splits text into plain and matched pieces for a case-insensitive search. */
export function highlightSegments(text: string, query: string): Segment[] {
	const needle = query.trim().toLowerCase();
	if (!needle) return [{ text, hit: false }];
	const haystack = text.toLowerCase();
	const out: Segment[] = [];
	let i = 0;
	while (i < text.length) {
		const at = haystack.indexOf(needle, i);
		if (at < 0) {
			out.push({ text: text.slice(i), hit: false });
			break;
		}
		if (at > i) out.push({ text: text.slice(i, at), hit: false });
		out.push({ text: text.slice(at, at + needle.length), hit: true });
		i = at + needle.length;
	}
	return out;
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
