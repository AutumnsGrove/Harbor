// The browser half of the highlight anchor. Every rule here mirrors the Go
// side exactly — anchor.Normalise for the text, and extract.textOf for how the
// reader's DOM flattens to that text — because a quote is only found if both
// sides cut the same string. The server still decides where a highlight lands
// (anchor.Resolve); this file only reports what the owner selected and paints
// the spans the server resolved.

/** The 40 code points of context either side, matching anchor.Context. */
export const CONTEXT = 40;

/** Characters dropped entirely: zero-width marks and the soft hyphen. */
const DROPPED = new Set([0x200b, 0x200c, 0x200d, 0x2060, 0xfeff, 0x00ad]);

/** Smart quotes and primes folded to ASCII, matching anchor.foldRune. */
const FOLD = new Map<number, number>([
	[0x2018, 0x27],
	[0x2019, 0x27],
	[0x201a, 0x27],
	[0x201b, 0x27],
	[0x2032, 0x27],
	[0x2035, 0x27],
	[0x201c, 0x22],
	[0x201d, 0x22],
	[0x201e, 0x22],
	[0x201f, 0x22],
	[0x2033, 0x22],
	[0x2036, 0x22]
]);

/** Go's unicode.IsSpace, which has U+0085 where JavaScript's `\s` does not. */
function isSpace(cp: number): boolean {
	return cp === 0x20 || (cp >= 0x09 && cp <= 0x0d) || cp === 0x85 || cp === 0xa0 || cp === 0x1680 ||
		(cp >= 0x2000 && cp <= 0x200a) || cp === 0x2028 || cp === 0x2029 || cp === 0x202f ||
		cp === 0x205f || cp === 0x3000;
}

/**
 * The plain text a highlight is anchored in: Unicode NFC, smart quotes and
 * primes folded to ASCII, zero-width characters and soft hyphens dropped,
 * every run of whitespace collapsed to one space and trimmed. Idempotent.
 */
export function normalise(input: string): string {
	let out = '';
	let pendingSpace = false;
	let wrote = false;
	for (const ch of input.normalize('NFC')) {
		const cp = FOLD.get(ch.codePointAt(0)!) ?? ch.codePointAt(0)!;
		if (DROPPED.has(cp)) continue;
		if (isSpace(cp)) {
			pendingSpace = wrote;
			continue;
		}
		if (pendingSpace) {
			out += ' ';
			pendingSpace = false;
		}
		out += String.fromCodePoint(cp);
		wrote = true;
	}
	return out.normalize('NFC');
}

/** The block-level tags whose boundaries become a space, matching extract.blockTags. */
const BLOCK_TAGS = new Set([
	'P', 'H1', 'H2', 'H3', 'H4', 'H5', 'H6', 'BLOCKQUOTE', 'PRE', 'HR',
	'UL', 'OL', 'LI', 'DL', 'DT', 'DD', 'TABLE', 'THEAD', 'TBODY', 'TFOOT',
	'TR', 'TD', 'TH', 'CAPTION', 'FIGURE', 'FIGCAPTION'
]);

/** One piece of the reader's DOM: a text node, or the space at a block boundary. */
type Chunk = { node: Text | null; data: string };

function chunks(root: Node): Chunk[] {
	const out: Chunk[] = [];
	const walk = (node: Node) => {
		if (node.nodeType === Node.TEXT_NODE) {
			out.push({ node: node as Text, data: (node as Text).data });
			return;
		}
		if (node.nodeType === Node.ELEMENT_NODE) {
			const el = node as Element;
			const boundary = BLOCK_TAGS.has(el.tagName.toUpperCase()) || el.tagName.toUpperCase() === 'BR';
			if (boundary) out.push({ node: null, data: ' ' });
			for (let child = node.firstChild; child; child = child.nextSibling) walk(child);
			if (boundary) out.push({ node: null, data: ' ' });
			return;
		}
		for (let child = node.firstChild; child; child = child.nextSibling) walk(child);
	};
	walk(root);
	return out;
}

/**
 * The reader's DOM as plain text: text nodes in document order, a space at
 * every block boundary and `<br>`, exactly as the server flattens the
 * sanitised HTML. Not normalised — pass it to normalise().
 */
export function flatten(root: Node): string {
	return chunks(root)
		.map((chunk) => chunk.data)
		.join('');
}

/** Where one code point of the normalised text came from in the DOM. */
export type Source = { node: Text | null; start: number; end: number };

export type Entry = { cp: number; src: Source };

/** The reader text as the DOM reads it, with one entry per code point. */
export type SpanIndex = { text: string; entries: Entry[] };

// entriesFor folds and collapses the chunks into one entry per code point,
// remembering the text node and code unit range each came from.
function entriesFor(root: Node): Entry[] {
	const raw: Entry[] = [];
	let pendingSpace: Source | null = null;
	let wrote = false;

	for (const chunk of chunks(root)) {
		const data = chunk.node ? chunk.node.data : chunk.data;
		for (let i = 0; i < data.length; ) {
			const cp = data.codePointAt(i)!;
			const len = cp > 0xffff ? 2 : 1;
			const src: Source = chunk.node ? { node: chunk.node, start: i, end: i + len } : { node: null, start: 0, end: 0 };
			const folded = FOLD.get(cp) ?? cp;
			i += len;
			if (DROPPED.has(folded)) continue;
			if (isSpace(folded)) {
				pendingSpace = wrote ? src : null;
				continue;
			}
			if (pendingSpace) {
				raw.push({ cp: 0x20, src: pendingSpace });
				pendingSpace = null;
			}
			raw.push({ cp: folded, src });
			wrote = true;
		}
	}

	// NFC over the folded stream, keeping a mapping: a cluster that composes
	// ("e" + U+0301 -> "é") maps to the whole cluster's source range, so
	// painting any part of it paints the whole cluster.
	const out: Entry[] = [];
	const combining = /\p{M}/u;
	for (let i = 0; i < raw.length; ) {
		let j = i + 1;
		while (j < raw.length) {
			const next = raw[j];
			if (!next || next.cp === 0x20 || !combining.test(String.fromCodePoint(next.cp))) break;
			j++;
		}
		const cluster = raw.slice(i, j);
		const first = cluster[0];
		if (!first) break;
		// Every cluster goes through NFC, singleton ones included: a single
		// code point can still have a canonical decomposition (U+212B ANGSTROM
		// SIGN normalises to U+00C5), and the server's text is composed.
		const composed = [...cluster.map((e) => String.fromCodePoint(e.cp)).join('').normalize('NFC')];
		const nonNull = cluster.filter((e) => e.src.node !== null);
		const firstNode = nonNull[0];
		const lastNode = nonNull[nonNull.length - 1];
		const merged: Source =
			firstNode && lastNode
				? { node: firstNode.src.node, start: firstNode.src.start, end: lastNode.src.end }
				: first.src;
		if (composed.length === cluster.length && composed.every((ch, k) => ch.codePointAt(0) === cluster[k]?.cp)) {
			out.push(...cluster);
		} else {
			for (const ch of composed) out.push({ cp: ch.codePointAt(0)!, src: merged });
		}
		i = j;
	}
	return out;
}

/** The normalised text as the DOM currently reads, and where each code point lives. */
export function indexed(root: Node): SpanIndex {
	const entries = entriesFor(root);
	return { text: entries.map((e) => String.fromCodePoint(e.cp)).join(''), entries };
}

/**
 * The DOM range for a span given an already-built index, or null when the DOM
 * no longer reads as that text (the page changed under us) or the span is out
 * of bounds. Offsets are code point indices, the same rune offsets the API's
 * `start`/`end` use. A caller that walks many spans (the moving word
 * highlight) builds the index once and reuses it; painting a highlight that
 * moves nodes into a mark keeps the nodes in the document, so the same index
 * still finds them.
 */
export function spanRange(mapped: SpanIndex, text: string, start: number, end: number): Range | null {
	if (mapped.text !== text) return null;
	let from = Math.max(0, start);
	let to = Math.min(mapped.entries.length, end);
	while (from < to && !mapped.entries[from]?.src.node) from++;
	while (to > from && !mapped.entries[to - 1]?.src.node) to--;
	if (from >= to) return null;
	const first = mapped.entries[from]?.src;
	const last = mapped.entries[to - 1]?.src;
	if (!first?.node || !last?.node) return null;
	const range = document.createRange();
	range.setStart(first.node, first.start);
	range.setEnd(last.node, last.end);
	return range;
}

/**
 * The DOM range for a span of the item's normalised text, or null when the DOM
 * no longer reads as that text or the span is out of bounds.
 */
export function domRangeForSpan(root: Node, text: string, start: number, end: number): Range | null {
	return spanRange(indexed(root), text, start, end);
}

/** What the client sends when the owner highlights a selection. */
export type SelectionAnchor = { quote: string; prefix: string; suffix: string; ordinal: number };

/** Non-overlapping occurrences of quote in text, in code point offsets. */
function occurrences(text: readonly string[], quote: readonly string[]): number[] {
	const found: number[] = [];
	if (quote.length === 0) return found;
	for (let i = 0; i + quote.length <= text.length; ) {
		let match = true;
		for (let j = 0; j < quote.length; j++) {
			if (text[i + j] !== quote[j]) {
				match = false;
				break;
			}
		}
		if (match) {
			found.push(i);
			i += quote.length;
		} else {
			i++;
		}
	}
	return found;
}

/**
 * Turns a DOM selection inside the reader into the anchor the API takes. The
 * quote is normalised; the ordinal is the occurrence nearest the selection's
 * position in the text (so a repeated quote picks the one the owner selected);
 * the prefix and suffix are the 40 code points either side.
 *
 * A selection that normalises to nothing is not a selection (null). One whose
 * text is not in the server's text is still returned — the server stores it
 * detached rather than losing the owner's selection.
 */
export function anchorFromSelection(root: HTMLElement, text: string, range: Range): SelectionAnchor | null {
	if (range.collapsed) return null;
	if (!root.contains(range.commonAncestorContainer)) return null;
	const quote = normalise(range.toString());
	if (!quote) return null;

	const before = document.createRange();
	before.setStart(root, 0);
	before.setEnd(range.startContainer, range.startOffset);
	const holder = document.createElement('div');
	holder.appendChild(before.cloneContents());
	const beforeLength = [...normalise(flatten(holder))].length;

	const textCps = Array.from(text);
	const quoteCps = Array.from(quote);
	const where = occurrences(textCps, quoteCps);
	if (where.length === 0) {
		return { quote, prefix: '', suffix: '', ordinal: 0 };
	}
	let ordinal = 0;
	let best = Infinity;
	let start = 0;
	for (let i = 0; i < where.length; i++) {
		const at = where[i];
		if (at === undefined) continue;
		const distance = Math.abs(at - beforeLength);
		if (distance < best) {
			best = distance;
			ordinal = i;
			start = at;
		}
	}
	const prefix = textCps.slice(Math.max(0, start - CONTEXT), start).join('');
	const suffix = textCps.slice(start + quoteCps.length, start + quoteCps.length + CONTEXT).join('');
	return { quote, prefix, suffix, ordinal };
}
