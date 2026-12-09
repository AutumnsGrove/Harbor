import { describe, expect, it } from 'vitest';

import { classifyQuick, trimLink } from './quick';

describe('classifyQuick', () => {
	it('is nothing for an empty field', () => {
		expect(classifyQuick('')).toBeNull();
		expect(classifyQuick('  \n ')).toBeNull();
	});

	it('takes a pasted link as the link alone', () => {
		expect(classifyQuick('  https://example.com/a?x=1  ')).toEqual({ url: 'https://example.com/a?x=1' });
	});

	it('keeps the sentence as the note when it has a link in it', () => {
		expect(classifyQuick('read this https://example.com/b later')).toEqual({
			url: 'https://example.com/b',
			note: 'read this https://example.com/b later'
		});
	});

	it('adds a scheme to a bare host', () => {
		expect(classifyQuick('example.com/page')).toEqual({ url: 'https://example.com/page' });
	});

	it('treats everything else as a note', () => {
		expect(classifyQuick('move media off the SD card')).toEqual({ note: 'move media off the SD card' });
		expect(classifyQuick('v1.2 is out')).toEqual({ note: 'v1.2 is out' });
		expect(classifyQuick('milk')).toEqual({ note: 'milk' });
	});
});

describe('links inside a sentence', () => {
	it('lose the punctuation the sentence put after them', () => {
		expect(classifyQuick('Read this https://example.com/a., it is good')?.url).toBe('https://example.com/a');
		expect(classifyQuick('see (https://example.com/b).')?.url).toBe('https://example.com/b');
		expect(classifyQuick('https://example.com/c!')).toEqual({ url: 'https://example.com/c' });
	});

	it('keep a bracket that belongs to the address', () => {
		expect(trimLink('https://en.wikipedia.org/wiki/Go_(language)')).toBe('https://en.wikipedia.org/wiki/Go_(language)');
		expect(trimLink('https://en.wikipedia.org/wiki/Go_(language)).')).toBe('https://en.wikipedia.org/wiki/Go_(language)');
		expect(trimLink('https://example.com/path/')).toBe('https://example.com/path/');
	});
});
