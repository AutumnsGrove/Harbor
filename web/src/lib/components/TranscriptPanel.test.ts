// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';

import TranscriptPanel from './TranscriptPanel.svelte';

afterEach(() => {
	cleanup();
	vi.unstubAllGlobals();
});

function transcriptFetch() {
	return vi.fn(
		async () =>
			new Response(
				JSON.stringify({
					state: 'ok',
					lang: 'en',
					text: '[0:00] Hello metric world\n\n[1:05] The metric age'
				}),
				{ status: 200, headers: { 'content-type': 'application/json' } }
			)
	);
}

describe('TranscriptPanel', () => {
	it('opens, loads lazily, marks finds and links timestamps into the video', async () => {
		const fetchMock = transcriptFetch();
		vi.stubGlobal('fetch', fetchMock);
		render(TranscriptPanel, {
			id: 'v',
			url: 'https://www.youtube.com/watch?v=HDKUEXBF3B4',
			transcriptState: 'ok',
			lang: 'en'
		});

		expect(fetchMock).not.toHaveBeenCalled();
		await fireEvent.click(screen.getByRole('button', { name: /Transcript/ }));
		await screen.findByText(/Hello/);
		expect(fetchMock).toHaveBeenCalledWith(
			'/api/items/v/transcript',
			expect.objectContaining({ credentials: 'same-origin' })
		);

		const input = screen.getByLabelText('Find in transcript');
		await fireEvent.input(input, { target: { value: 'metric' } });
		const marks = screen.getAllByText('metric', { selector: 'mark' });
		expect(marks).toHaveLength(2);

		const stamp = screen.getByText('1:05');
		expect(stamp.getAttribute('href')).toContain('t=65s');
		expect(stamp.getAttribute('target')).toBe('_blank');
	});

	it('says in one line that a video has no captions', () => {
		render(TranscriptPanel, {
			id: 'v',
			url: 'https://www.youtube.com/watch?v=HDKUEXBF3B4',
			transcriptState: 'unavailable'
		});
		expect(screen.getByText(/no captions to read/)).toBeTruthy();
		expect(screen.queryByRole('button')).toBeNull();
	});

	it('renders nothing for a row that was never looked at', () => {
		const { container } = render(TranscriptPanel, {
			id: 'v',
			url: 'https://www.youtube.com/watch?v=HDKUEXBF3B4'
		});
		expect(container.querySelector('section')).toBeNull();
	});
});
