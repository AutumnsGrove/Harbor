import { describe, expect, it } from 'vitest';

import {
	COLUMNS_KEY,
	DEFAULT_COLUMNS,
	MAX_COLUMNS,
	MAX_MOBILE_COLUMNS,
	normalizeColumns,
	readColumns,
	writeColumns
} from './columns';

function fakeStorage(initial: string | null = null) {
	let value = initial;
	return {
		getItem: (key: string) => (key === COLUMNS_KEY ? value : null),
		setItem: (key: string, next: string) => {
			if (key === COLUMNS_KEY) value = next;
		},
		read: () => value
	};
}

describe('column preferences', () => {
	it('defaults to two columns on phones and four on tablets and desktops', () => {
		expect(DEFAULT_COLUMNS).toEqual({ mobile: 2, wide: 4 });
		expect(readColumns(fakeStorage())).toEqual(DEFAULT_COLUMNS);
	});

	it('reads the two stored values independently', () => {
		const storage = fakeStorage(JSON.stringify({ mobile: 1, wide: 6 }));

		expect(readColumns(storage)).toEqual({ mobile: 1, wide: 6 });
	});

	it('caps phones at two and the wide layout at six', () => {
		expect(normalizeColumns({ mobile: 5, wide: 9 })).toEqual({
			mobile: MAX_MOBILE_COLUMNS,
			wide: MAX_COLUMNS
		});
	});

	it('falls back for garbage instead of handing the grid a bad count', () => {
		expect(normalizeColumns(null)).toEqual(DEFAULT_COLUMNS);
		expect(normalizeColumns({ mobile: 'three', wide: 0 })).toEqual(DEFAULT_COLUMNS);
		expect(normalizeColumns({ mobile: -1, wide: 2.5 })).toEqual(DEFAULT_COLUMNS);
		expect(readColumns(fakeStorage('not json'))).toEqual(DEFAULT_COLUMNS);
	});

	it('writes both values back and normalizes what it stores', () => {
		const storage = fakeStorage();

		const saved = writeColumns({ mobile: 2, wide: 8 }, storage);

		expect(saved).toEqual({ mobile: 2, wide: 6 });
		expect(JSON.parse(storage.read() ?? '')).toEqual({ mobile: 2, wide: 6 });
		expect(readColumns(storage)).toEqual({ mobile: 2, wide: 6 });
	});

	it('survives a storage that refuses writes', () => {
		const storage = {
			getItem: () => null,
			setItem: () => {
				throw new Error('quota');
			}
		};

		expect(writeColumns({ mobile: 1, wide: 3 }, storage)).toEqual({ mobile: 1, wide: 3 });
	});
});
