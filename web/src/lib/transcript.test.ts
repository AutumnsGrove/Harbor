import { describe, expect, it } from 'vitest';

import { highlightSegments, parseTranscript, watchLink } from './transcript';

describe('parseTranscript', () => {
	it('reads paragraph timestamps in m:ss and h:mm:ss', () => {
		const got = parseTranscript('[0:00] first words\n\n[1:15] after the pause\n\n[3:04:05] much later');
		expect(got.map((p) => p.at)).toEqual([0, 75, 11045]);
		expect(got.map((p) => p.label)).toEqual(['0:00', '1:15', '3:04:05']);
		expect(got[2]?.text).toBe('much later');
	});

	it('keeps untimed paragraphs and drops empty ones', () => {
		const got = parseTranscript('plain words\n\n\n\n[0:10] timed');
		expect(got).toHaveLength(2);
		expect(got[0]).toEqual({ at: null, label: '', text: 'plain words' });
		expect(got[1]?.at).toBe(10);
	});
});

describe('highlightSegments', () => {
	it('marks every case-insensitive hit', () => {
		expect(highlightSegments('Metric system, a metric age', 'METRIC')).toEqual([
			{ text: 'Metric', hit: true },
			{ text: ' system, a ', hit: false },
			{ text: 'metric', hit: true },
			{ text: ' age', hit: false }
		]);
	});

	it('returns one plain segment for an empty query or no hit', () => {
		expect(highlightSegments('hello', '  ')).toEqual([{ text: 'hello', hit: false }]);
		expect(highlightSegments('hello', 'zzz')).toEqual([{ text: 'hello', hit: false }]);
	});

	it('marks the right characters after a character whose lowercase is longer', () => {
		const segs = highlightSegments('İstanbul metric', 'metric');
		expect(segs).toEqual([
			{ text: 'İstanbul ', hit: false },
			{ text: 'metric', hit: true }
		]);
		const two = highlightSegments('İİ metric and metric', 'metric');
		expect(two.filter((s) => s.hit).map((s) => s.text)).toEqual(['metric', 'metric']);
	});

	it('treats regex metacharacters in the query literally', () => {
		expect(highlightSegments('a.b axb (x)', 'a.b')).toEqual([
			{ text: 'a.b', hit: true },
			{ text: ' axb (x)', hit: false }
		]);
		expect(highlightSegments('f(x) here', '(x)')).toEqual([
			{ text: 'f', hit: false },
			{ text: '(x)', hit: true },
			{ text: ' here', hit: false }
		]);
	});
});

describe('watchLink', () => {
	it('adds t= to youtube watch and short links', () => {
		expect(watchLink('https://www.youtube.com/watch?v=HDKUEXBF3B4', 75)).toBe(
			'https://www.youtube.com/watch?v=HDKUEXBF3B4&t=75s'
		);
		expect(watchLink('https://youtu.be/HDKUEXBF3B4', 12)).toBe('https://youtu.be/HDKUEXBF3B4?t=12s');
	});

	it('returns null for other sites and bad URLs', () => {
		expect(watchLink('https://example.test/watch?v=1', 10)).toBeNull();
		expect(watchLink(null, 10)).toBeNull();
		expect(watchLink('not a url', 10)).toBeNull();
	});
});
