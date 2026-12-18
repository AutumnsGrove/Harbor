import { describe, expect, it } from 'vitest';

import { fromLocalInput, sameMinute, toLocalInput } from './dates';

describe('the edit form dates', () => {
	it('round-trips an instant through the local input', () => {
		const iso = '2025-03-01T09:30:00.000Z';
		const local = toLocalInput(iso);
		expect(local).toMatch(/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}$/);
		expect(fromLocalInput(local)).toBe(iso);
	});

	it('says nothing for a value that is not a date', () => {
		expect(toLocalInput('not a date')).toBe('');
		expect(fromLocalInput('')).toBeNull();
		expect(fromLocalInput('nonsense')).toBeNull();
	});

	it('treats an untouched field as unchanged, whatever its seconds', () => {
		const iso = '2025-03-01T09:30:41.123Z';
		expect(sameMinute(toLocalInput(iso), iso)).toBe(true);
		expect(sameMinute('2020-01-01T00:00', iso)).toBe(false);
	});
});
