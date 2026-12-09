import { describe, expect, it } from 'vitest';

import { classifyQuick } from './quick';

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
