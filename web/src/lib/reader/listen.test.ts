import { describe, expect, it } from 'vitest';

import type { ListenPart, ListenWord } from '#lib/api';

import { boxesForRange, elapsedForPart, formatClock, partStartMs, totalDurationMs, wordIndexAt } from './listen';

const WORDS: ListenWord[] = [
	[0, 2, 0, 200],
	[3, 7, 200, 400],
	[8, 11, 500, 700]
];

describe('wordIndexAt', () => {
	it('returns -1 when there are no words', () => {
		expect(wordIndexAt([], 0)).toBe(-1);
	});

	it('picks the word being spoken, including at boundaries', () => {
		expect(wordIndexAt(WORDS, 0)).toBe(0);
		expect(wordIndexAt(WORDS, 199)).toBe(0);
		expect(wordIndexAt(WORDS, 200)).toBe(1);
		expect(wordIndexAt(WORDS, 399)).toBe(1);
		expect(wordIndexAt(WORDS, 500)).toBe(2);
		expect(wordIndexAt(WORDS, 700)).toBe(2);
	});

	it('keeps the previous word lit in a gap between words', () => {
		// 400-500 is a pause after "dawn": the cursor waits on "dawn" rather
		// than blinking off before "the".
		expect(wordIndexAt(WORDS, 450)).toBe(1);
	});

	it('stays on the last word after the end and the first before the start', () => {
		expect(wordIndexAt(WORDS, -50)).toBe(0);
		expect(wordIndexAt(WORDS, 99999)).toBe(2);
	});

	it('finds the right word in a long timeline', () => {
		const long: ListenWord[] = Array.from({ length: 500 }, (_, i) => [i * 2, i * 2 + 2, i * 100, i * 100 + 100]);
		expect(wordIndexAt(long, 0)).toBe(0);
		expect(wordIndexAt(long, 25_050)).toBe(250);
		expect(wordIndexAt(long, 49_999)).toBe(499);
	});
});

describe('the listen clock', () => {
	const parts: ListenPart[] = [
		{ audio: '/a', duration_ms: 400 },
		{ audio: '/b', duration_ms: 600 },
		{ audio: '/c', duration_ms: 500 }
	];

	it('formats milliseconds as m:ss and never negative', () => {
		expect(formatClock(0)).toBe('0:00');
		expect(formatClock(999)).toBe('0:00');
		expect(formatClock(1000)).toBe('0:01');
		expect(formatClock(12_000)).toBe('0:12');
		expect(formatClock(123_000)).toBe('2:03');
		expect(formatClock(-5)).toBe('0:00');
		expect(formatClock(Number.NaN)).toBe('0:00');
	});

	it('adds up part lengths and places each part on the same clock', () => {
		expect(partStartMs(parts, 0)).toBe(0);
		expect(partStartMs(parts, 1)).toBe(400);
		expect(partStartMs(parts, 2)).toBe(1000);
		expect(partStartMs(parts, 3)).toBe(1500);
		expect(totalDurationMs(parts)).toBe(1500);
		expect(totalDurationMs([], 2600)).toBe(2600);
		expect(elapsedForPart(parts, 1, 250)).toBe(650);
		expect(elapsedForPart(parts, 2, 100)).toBe(1100);
		expect(elapsedForPart(parts, 0, -10)).toBe(0);
	});
});

describe('boxesForRange', () => {
	function rect(left: number, top: number, width: number, height: number): DOMRect {
		return {
			left,
			top,
			width,
			height,
			right: left + width,
			bottom: top + height,
			x: left,
			y: top,
			toJSON: () => ({})
		} as DOMRect;
	}

	function wrapper(): Element {
		return {
			getBoundingClientRect: () => rect(10, 20, 500, 400)
		} as unknown as Element;
	}

	it('positions each word rectangle inside the wrapper', () => {
		const range = {
			getClientRects: () => [rect(60, 100, 30, 18), rect(10, 120, 24, 18)]
		} as unknown as Range;
		expect(boxesForRange(range, wrapper())).toEqual([
			{ left: 50, top: 80, width: 30, height: 18 },
			{ left: 0, top: 100, width: 24, height: 18 }
		]);
	});

	it('drops rectangles with no area so an unlaid-out word paints nothing', () => {
		const range = {
			getClientRects: () => [rect(0, 0, 0, 0), rect(60, 100, 30, 18)]
		} as unknown as Range;
		expect(boxesForRange(range, wrapper())).toEqual([{ left: 50, top: 80, width: 30, height: 18 }]);
	});

	it('falls back to getBoundingClientRect when getClientRects is missing', () => {
		const range = {
			getBoundingClientRect: () => rect(60, 100, 30, 18)
		} as unknown as Range;
		expect(boxesForRange(range, wrapper())).toEqual([{ left: 50, top: 80, width: 30, height: 18 }]);
	});
});
