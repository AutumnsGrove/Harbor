// @vitest-environment jsdom
import { describe, expect, it } from 'vitest';

import { paintHighlights, unwrap } from './paint';
import { anchorFromSelection, domRangeForSpan, flatten, normalise, indexed } from './text';

// The browser half of the highlight anchor has to agree with the Go side
// (server/internal/anchor and extract/render.go), so the normalise cases are
// the same ones anchor_test.go holds.

const ARTICLE = `
<h1 data-block="0">The Harbor at Dusk</h1>
<p data-block="1">At dawn the keeper walks the <em>pier</em> and sees that the lamp is lit. He writes it down in the log.</p>
<p data-block="2">By noon the gulls sit on the railings and the lamp is lit. Nobody notices in the daylight.</p>
<blockquote data-block="3"><p>A quiet word from the dock.</p></blockquote>
<ul data-block="4"><li>first item</li><li>second item</li></ul>
`;

const ARTICLE_TEXT =
	'The Harbor at Dusk At dawn the keeper walks the pier and sees that the lamp is lit. He writes it down in the log. ' +
	'By noon the gulls sit on the railings and the lamp is lit. Nobody notices in the daylight. ' +
	'A quiet word from the dock. first item second item';

function fixture(html = ARTICLE): HTMLElement {
	const root = document.createElement('div');
	root.innerHTML = html;
	document.body.appendChild(root);
	return root;
}

function textNode(root: Node, contains: string): Text {
	const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
	for (let node = walker.nextNode(); node; node = walker.nextNode()) {
		if ((node as Text).data.includes(contains)) return node as Text;
	}
	throw new Error(`no text node holds ${JSON.stringify(contains)}`);
}

/** A range over the substring within one text node. */
function rangeFor(node: Text, fromText: string, length?: number): Range {
	const at = node.data.indexOf(fromText);
	if (at < 0) throw new Error(`node does not hold ${fromText}`);
	const range = document.createRange();
	range.setStart(node, at);
	range.setEnd(node, at + (length ?? fromText.length));
	return range;
}

describe('normalise', () => {
	const cases: Array<[string, string, string]> = [
		['collapses whitespace', '  the \t lamp\n\nis   lit  ', 'the lamp is lit'],
		['folds smart quotes and primes', '\u201cthe harbor\u2019s lamp\u201d', '"the harbor\'s lamp"'],
		['drops zero-width characters', 'The\u200b lamp\u2060 is\ufeff lit', 'The lamp is lit'],
		['drops soft hyphen', 'har\u00adbor', 'harbor'],
		['non-breaking space is whitespace', 'the\u00a0lamp is lit', 'the lamp is lit'],
		['next-line space is whitespace', 'the\u0085lamp is lit', 'the lamp is lit'],
		['NFC composes', 'e\u0301', '\u00e9'],
		['NFC composes once a dropped rune is out of the way', 'e\u200b\u0301', '\u00e9'],
		['already normal', 'the lamp is lit', 'the lamp is lit'],
		['empty', ' \n\t ', '']
	];
	for (const [name, input, want] of cases) {
		it(name, () => {
			expect(normalise(input)).toBe(want);
			expect(normalise(want)).toBe(want);
		});
	}
});

describe('flatten and indexed', () => {
	it('flattens the reader DOM to the same normalised text the server flattens to', () => {
		const root = fixture();
		expect(normalise(flatten(root))).toBe(ARTICLE_TEXT);
		expect(indexed(root).text).toBe(ARTICLE_TEXT);
	});

	it('treats <br> and nested blocks as word boundaries', () => {
		const root = fixture('<p>one<br>two</p><blockquote><p>three</p><p>four</p></blockquote>');
		expect(normalise(flatten(root))).toBe('one two three four');
	});

	it('normalises a singleton code point that NFC would compose (U+212B -> U+00C5)', () => {
		const root = fixture('<p>The \u212b is the unit.</p>');
		const text = 'The \u00c5 is the unit.';
		expect(indexed(root).text).toBe(text);
		expect(normalise('\u212b')).toBe('\u00c5');
		const range = domRangeForSpan(root, text, 4, 5);
		expect(range?.toString()).toBe('\u212b');
	});

	it('maps a composed character back to the text node it came from', () => {
		const root = fixture('<p>The cafe\u0301 is open.</p>');
		expect(indexed(root).text).toBe('The caf\u00e9 is open.');
		const range = domRangeForSpan(root, 'The caf\u00e9 is open.', 4, 11);
		expect(range?.toString()).toBe('cafe\u0301 is');
	});
});

describe('domRangeForSpan', () => {
	it('finds a span inside one text node', () => {
		const root = fixture();
		const start = ARTICLE_TEXT.indexOf('the gulls sit on the railings');
		const range = domRangeForSpan(root, ARTICLE_TEXT, start, start + 'the gulls sit on the railings'.length);
		expect(range?.toString()).toBe('the gulls sit on the railings');
	});

	it('finds a span that crosses inline markup', () => {
		const root = fixture();
		const quote = 'walks the pier and sees';
		const start = ARTICLE_TEXT.indexOf(quote);
		const range = domRangeForSpan(root, ARTICLE_TEXT, start, start + quote.length);
		expect(range?.toString()).toBe(quote);
	});

	it('finds a span that crosses a block boundary', () => {
		const root = fixture();
		const quote = 'in the log. By noon';
		const start = ARTICLE_TEXT.indexOf(quote);
		const range = domRangeForSpan(root, ARTICLE_TEXT, start, start + quote.length);
		// The DOM keeps the raw whitespace between the blocks; normalising it
		// gives the single space the anchor text has.
		expect(normalise(range!.toString())).toBe(quote);
	});

	it('returns null when the DOM no longer reads as the server text', () => {
		const root = fixture('<p>something else entirely</p>');
		expect(domRangeForSpan(root, ARTICLE_TEXT, 0, 5)).toBeNull();
	});

	it('returns null for a span out of bounds or reversed', () => {
		const root = fixture('<p>one two</p>');
		expect(domRangeForSpan(root, 'one two', 100, 200)).toBeNull();
		expect(domRangeForSpan(root, 'one two', 5, 2)).toBeNull();
	});

	it('maps offsets over folded quotes: the DOM keeps the curly quote', () => {
		const root = fixture('<p>She called it \u201cthe lamp\u201d and left.</p>');
		const text = normalise(flatten(root));
		expect(text).toBe('She called it "the lamp" and left.');
		const start = text.indexOf('"the lamp"');
		const range = domRangeForSpan(root, text, start, start + '"the lamp"'.length);
		expect(range?.toString()).toBe('\u201cthe lamp\u201d');
	});
});

describe('paintHighlights', () => {
	const quote = 'the gulls sit on the railings';
	const start = ARTICLE_TEXT.indexOf(quote);

	it('wraps the span in a mark carrying the id and colour, leaving the text alone', () => {
		const root = fixture();
		const count = paintHighlights(root, ARTICLE_TEXT, [{ id: 'h1', color: 'amber', start, end: start + quote.length }]);
		expect(count).toBe(1);
		const mark = root.querySelector('mark.hl.hl-amber');
		expect(mark?.getAttribute('data-highlight-id')).toBe('h1');
		expect(mark?.textContent).toBe(quote);
		expect(indexed(root).text).toBe(ARTICLE_TEXT);
		expect(normalise(flatten(root))).toBe(ARTICLE_TEXT);
	});

	it('paints two highlights in the same paragraph', () => {
		const root = fixture();
		const second = 'the lamp is lit.';
		const secondStart = ARTICLE_TEXT.indexOf(second);
		const count = paintHighlights(root, ARTICLE_TEXT, [
			{ id: 'h1', color: 'amber', start, end: start + quote.length },
			{ id: 'h2', color: 'teal', start: secondStart, end: secondStart + second.length }
		]);
		expect(count).toBe(2);
		expect(root.querySelectorAll('mark.hl')).toHaveLength(2);
		expect(root.querySelector('mark.hl-teal')?.textContent).toBe(second);
	});

	it('replaces an earlier paint rather than nesting marks', () => {
		const root = fixture();
		paintHighlights(root, ARTICLE_TEXT, [{ id: 'h1', color: 'amber', start, end: start + quote.length }]);
		const count = paintHighlights(root, ARTICLE_TEXT, [
			{ id: 'h2', color: 'blue', start: start, end: start + quote.length }
		]);
		expect(count).toBe(1);
		const marks = root.querySelectorAll('mark.hl');
		expect(marks).toHaveLength(1);
		const mark = marks[0]!;
		expect(mark.getAttribute('data-highlight-id')).toBe('h2');
		expect(mark.className).toContain('hl-blue');
	});

	it('skips a span that overlaps an already painted one, but paints the rest', () => {
		const root = fixture();
		const overlapping = start + 4;
		const other = ARTICLE_TEXT.indexOf('Every', 0) >= 0 ? 0 : ARTICLE_TEXT.indexOf('The Harbor at Dusk');
		const count = paintHighlights(root, ARTICLE_TEXT, [
			{ id: 'h1', color: 'amber', start, end: start + quote.length },
			{ id: 'h2', color: 'teal', start: overlapping, end: overlapping + 10 },
			{ id: 'h3', color: 'blue', start: other, end: other + 'The Harbor at Dusk'.length }
		]);
		expect(count).toBe(2);
		expect(root.querySelector('[data-highlight-id="h2"]')).toBeNull();
		expect(root.querySelector('[data-highlight-id="h1"]')).not.toBeNull();
		expect(root.querySelector('[data-highlight-id="h3"]')).not.toBeNull();
	});

	it('leaves the DOM untouched when the text does not match', () => {
		const root = fixture('<p>one two three</p>');
		const count = paintHighlights(root, 'something else', [{ id: 'h1', color: 'amber', start: 0, end: 3 }]);
		expect(count).toBe(0);
		expect(root.innerHTML).toBe('<p>one two three</p>');
	});

	it('unwrap puts the text back exactly', () => {
		const root = fixture();
		const before = root.innerHTML;
		paintHighlights(root, ARTICLE_TEXT, [{ id: 'h1', color: 'amber', start, end: start + quote.length }]);
		unwrap(root);
		expect(root.innerHTML).toBe(before);
		expect(root.querySelectorAll('mark')).toHaveLength(0);
	});
});

describe('anchorFromSelection', () => {
	it('turns a single-word selection into the anchor the API takes', () => {
		const root = fixture();
		const node = textNode(root, 'By noon the gulls');
		const range = rangeFor(node, 'gulls');
		const anchor = anchorFromSelection(root, ARTICLE_TEXT, range);
		expect(anchor).not.toBeNull();
		expect(anchor?.quote).toBe('gulls');
		expect(anchor?.ordinal).toBe(0);
		expect(anchor?.prefix.endsWith('By noon the ')).toBe(true);
		expect(anchor?.suffix.startsWith(' sit on the railings')).toBe(true);
	});

	it('keeps the selection when it ends mid-node', () => {
		const root = fixture();
		const node = textNode(root, 'He writes it down');
		const range = rangeFor(node, 'He writes', 'He wri'.length);
		const anchor = anchorFromSelection(root, ARTICLE_TEXT, range);
		expect(anchor?.quote).toBe('He wri');
		expect(anchor?.suffix.startsWith('tes it down in the log.')).toBe(true);
	});

	it('picks the occurrence the owner selected for a repeated quote', () => {
		const root = fixture();
		const node = textNode(root, 'By noon the gulls sit on the railings and the lamp is lit.');
		const range = rangeFor(node, 'the lamp is lit.');
		const anchor = anchorFromSelection(root, ARTICLE_TEXT, range);
		expect(anchor?.quote).toBe('the lamp is lit.');
		// The second occurrence (in the noon paragraph), not the first.
		expect(anchor?.ordinal).toBe(1);
		expect(anchor?.prefix.endsWith('the railings and ')).toBe(true);
		expect(anchor?.suffix.startsWith(' Nobody notices')).toBe(true);
	});

	it('normalises whitespace and quotes in the selected text', () => {
		const root = fixture('<p>She said \u201cnot\n  now\u201d.</p>');
		const text = normalise(flatten(root));
		const quote = 'said "not now"';
		const start = text.indexOf(quote);
		const range = domRangeForSpan(root, text, start, start + quote.length)!;
		const anchor = anchorFromSelection(root, text, range);
		expect(anchor?.quote).toBe(quote);
	});

	it('reads the selection across a painted highlight', () => {
		const root = fixture();
		const quoted = 'sees that the lamp';
		const start = ARTICLE_TEXT.indexOf(quoted);
		paintHighlights(root, ARTICLE_TEXT, [
			{ id: 'h1', color: 'amber', start: ARTICLE_TEXT.indexOf('the lamp is lit.'), end: ARTICLE_TEXT.indexOf('the lamp is lit.') + 'the lamp is lit.'.length }
		]);
		const range = domRangeForSpan(root, ARTICLE_TEXT, start, start + quoted.length);
		expect(range?.toString()).toBe(quoted);
		// The text still flattens and normalises to what it was.
		expect(normalise(flatten(root))).toBe(ARTICLE_TEXT);
		const anchor = anchorFromSelection(root, ARTICLE_TEXT, range!);
		expect(anchor?.quote).toBe(quoted);
	});

	it('spans a block boundary with a single space', () => {
		const root = fixture();
		const quote = 'in the log. By noon';
		const start = ARTICLE_TEXT.indexOf(quote);
		const range = domRangeForSpan(root, ARTICLE_TEXT, start, start + quote.length)!;
		const anchor = anchorFromSelection(root, ARTICLE_TEXT, range);
		expect(anchor?.quote).toBe(quote);
		expect(anchor?.prefix.endsWith('He writes it down ')).toBe(true);
	});

	it('returns null for a collapsed selection, an empty one, or one outside the reader', () => {
		const root = fixture();
		const node = textNode(root, 'the gulls sit');
		const collapsed = document.createRange();
		collapsed.setStart(node, 3);
		collapsed.collapse(true);
		expect(anchorFromSelection(root, ARTICLE_TEXT, collapsed)).toBeNull();

		const gap = textNode(root, '\n');
		const blank = rangeFor(gap, '\n');
		expect(anchorFromSelection(root, ARTICLE_TEXT, blank)).toBeNull();

		const outside = document.createElement('p');
		outside.textContent = 'not the reader';
		const range = document.createRange();
		range.selectNodeContents(outside);
		expect(anchorFromSelection(root, ARTICLE_TEXT, range)).toBeNull();
	});

	it('returns a detached-to-be anchor when the quote is not in the server text', () => {
		const root = fixture('<p>text the server never sent</p>');
		const range = document.createRange();
		range.selectNodeContents(root);
		const anchor = anchorFromSelection(root, 'something else', range);
		expect(anchor).toEqual({ quote: 'text the server never sent', prefix: '', suffix: '', ordinal: 0 });
	});
});
