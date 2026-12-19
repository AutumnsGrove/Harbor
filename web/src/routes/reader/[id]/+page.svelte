<script lang="ts">
	// The reader: one article's extracted text, quiet and whole, with
	// select-to-highlight, the four colours, an annotation on each highlight,
	// and a separate group for highlights whose passage has changed so they are
	// never painted over a guessed sentence.
	import { onDestroy, tick, untrack } from 'svelte';
	import { page } from '$app/state';

	import {
		api,
		highlightColors,
		isApiError,
		type Highlight,
		type HighlightColor,
		type ListenReady,
		type ReaderResponse
	} from '#lib/api';
	import { anchorFromSelection, indexed, spanRange, type SelectionAnchor, type SpanIndex } from '#lib/reader/text';
	import { paintHighlights } from '#lib/reader/paint';
	import {
		boxesForRange,
		elapsedForPart,
		formatClock,
		partStartMs,
		totalDurationMs,
		wordIndexAt,
		type WordBox
	} from '#lib/reader/listen';

	import Icon from '../../../lib/components/Icon.svelte';

	const id = $derived(page.params.id ?? '');

	let loading = $state(true);
	let problem = $state<string | null>(null);
	let notice = $state<string | null>(null);
	let reader = $state<ReaderResponse | null>(null);
	let highlights = $state<Highlight[]>([]);

	// The article body is rebuilt from the server HTML whenever `paintGen`
	// changes, then highlighted in one pass — painting never edits the text.
	let articleEl = $state<HTMLElement | null>(null);
	let paintGen = $state(0);

	// The selection toolbar: the anchor is kept in state so the selection can
	// collapse (on touch, or when focus moves to the toolbar) without losing it.
	let selection = $state<SelectionAnchor | null>(null);
	let toolbarAt = $state({ top: 0, left: 0 });
	let toolbarEl = $state<HTMLElement | null>(null);

	let editing = $state<{ id: string; quote: string; note: string; color: HighlightColor } | null>(null);
	let editorNoteEl = $state<HTMLTextAreaElement | null>(null);
	let confirmingDelete = $state(false);
	let confirmingDetached = $state<string | null>(null);

	let busy = $state(false);
	let loadSeq = 0;
	let noticeTimer: ReturnType<typeof setTimeout> | undefined;

	// ── Listen: Glimmer narration through Harbor's proxy ─────────────────────
	// The host owns the reader; listening adds a moving word highlight painted
	// as an overlay over the text (never rewriting it) and a host-styled dock.
	const LISTEN_POLL_MS = 1200;

	let listening = $state(false);
	let listenPreparing = $state(false);
	let listenReady = $state<ListenReady | null>(null);
	let listenError = $state<string | null>(null);
	let listenJob = $state<string | null>(null);
	let listenDone = $state(0);
	let listenTotal = $state(0);
	let listenRun = 0;

	let partIndex = $state(0);
	let playing = $state(false);
	let elapsedMs = $state(0);
	let activeWord = $state<{ start: number; end: number } | null>(null);
	let wordBoxes = $state<WordBox[]>([]);
	let audioEl = $state<HTMLAudioElement | null>(null);
	let readingWrapEl = $state<HTMLElement | null>(null);
	let spanCache: { el: HTMLElement; mapped: SpanIndex } | null = null;
	let rafId: number | null = null;

	const listenDuration = $derived(
		listenReady ? totalDurationMs(listenReady.parts, listenReady.duration_ms) : 0
	);
	const listenShowDock = $derived(listening && reader?.listen === true);

	const placed = $derived(
		highlights
			.filter((hl) => !hl.detached && !hl.imported && hl.start !== undefined && hl.end !== undefined)
			.sort((a, b) => (a.start ?? 0) - (b.start ?? 0))
	);
	const detached = $derived(highlights.filter((hl) => hl.detached));

	function say(message: string) {
		notice = message;
		clearTimeout(noticeTimer);
		noticeTimer = setTimeout(() => (notice = null), 4000);
	}

	function message(error: unknown): string {
		if (isApiError(error)) return error.message;
		return error instanceof Error ? error.message : 'Something went wrong.';
	}

	function sleep(ms: number): Promise<void> {
		return new Promise((resolve) => setTimeout(resolve, ms));
	}

	function stopTicking() {
		if (rafId !== null && typeof cancelAnimationFrame === 'function') cancelAnimationFrame(rafId);
		rafId = null;
	}

	function updateClock() {
		const audio = audioEl;
		const ready = listenReady;
		if (!audio || !ready) return;
		elapsedMs = elapsedForPart(ready.parts, partIndex, Math.round(audio.currentTime * 1000));
		const index = wordIndexAt(ready.words, elapsedMs);
		if (index < 0) {
			activeWord = null;
			return;
		}
		const word = ready.words[index];
		if (!word) return;
		if (activeWord?.start !== word[0] || activeWord?.end !== word[1]) {
			activeWord = { start: word[0], end: word[1] };
		}
	}

	function startTicking() {
		if (typeof requestAnimationFrame !== 'function') return;
		stopTicking();
		const step = () => {
			updateClock();
			rafId = requestAnimationFrame(step);
		};
		rafId = requestAnimationFrame(step);
	}

	function stopListening() {
		listenRun++;
		listening = false;
		listenPreparing = false;
		listenReady = null;
		listenJob = null;
		listenError = null;
		listenDone = 0;
		listenTotal = 0;
		playing = false;
		partIndex = 0;
		elapsedMs = 0;
		activeWord = null;
		wordBoxes = [];
		stopTicking();
		const audio = audioEl;
		if (audio) {
			audio.pause();
			audio.removeAttribute('src');
			audio.load();
		}
	}

	function toggleListening() {
		if (listening) stopListening();
		else void startListening();
	}

	function applyReady(ready: ListenReady) {
		listenPreparing = false;
		listenError = null;
		listenReady = ready;
		partIndex = 0;
		elapsedMs = 0;
		activeWord = null;
		void (async () => {
			await tick();
			if (!listenReady) return;
			beginPart(0, true);
		})();
	}

	async function startListening() {
		const data = reader;
		if (!data || !data.listen) return;
		const run = ++listenRun;
		const audio = audioEl;
		if (audio) {
			audio.pause();
			audio.removeAttribute('src');
			audio.load();
		}
		stopTicking();
		listening = true;
		listenPreparing = true;
		listenReady = null;
		listenError = null;
		listenJob = null;
		listenDone = 0;
		listenTotal = 0;
		playing = false;
		partIndex = 0;
		elapsedMs = 0;
		activeWord = null;
		wordBoxes = [];
		try {
			let answer = await api.items.listenStart(data.item.id);
			while (true) {
				if (run !== listenRun || !listening) return;
				if (answer.state === 'ready') {
					applyReady(answer);
					return;
				}
				if (answer.state === 'failed') {
					listenPreparing = false;
					listenError = answer.message;
					return;
				}
				listenPreparing = true;
				listenDone = answer.done ?? 0;
				listenTotal = answer.total ?? 0;
				const job: string | null = answer.job ?? listenJob;
				if (!job) {
					listenPreparing = false;
					listenError = 'The narration did not start. Try Listen again in a moment.';
					return;
				}
				listenJob = job;
				await sleep(LISTEN_POLL_MS);
				if (run !== listenRun || !listening) return;
				answer = await api.items.listenPoll(data.item.id, job);
			}
		} catch (error) {
			if (run !== listenRun) return;
			listenPreparing = false;
			listenError = message(error);
		}
	}

	function beginPart(index: number, autoplay: boolean) {
		const ready = listenReady;
		const audio = audioEl;
		if (!ready || !audio) return;
		const part = ready.parts[index];
		if (!part) return;
		partIndex = index;
		elapsedMs = partStartMs(ready.parts, index);
		audio.src = part.audio;
		audio.load();
		if (autoplay) void playAudio();
	}

	async function playAudio() {
		const audio = audioEl;
		if (!audio || !listenReady) return;
		try {
			await audio.play();
			playing = true;
		} catch {
			// Autoplay was refused; the Play button in the dock is the way in.
			playing = false;
		}
	}

	function togglePlay() {
		const audio = audioEl;
		if (!audio || !listenReady) return;
		if (playing) {
			audio.pause();
			playing = false;
		} else {
			const part = listenReady.parts[partIndex];
			if (!part) return;
			if (!audio.getAttribute('src')) {
				beginPart(partIndex, true);
				return;
			}
			void playAudio();
		}
	}

	function onAudioPlay() {
		playing = true;
		updateClock();
		startTicking();
	}

	function onAudioPause() {
		playing = false;
		stopTicking();
		updateClock();
	}

	function onAudioEnded() {
		const ready = listenReady;
		if (!ready) return;
		if (partIndex + 1 < ready.parts.length) {
			beginPart(partIndex + 1, true);
			return;
		}
		playing = false;
		stopTicking();
		elapsedMs = totalDurationMs(ready.parts, ready.duration_ms);
		updateClock();
	}

	function onAudioError() {
		const audio = audioEl;
		if (!listening || !audio || !audio.getAttribute('src')) return;
		stopTicking();
		playing = false;
		listenReady = null;
		listenPreparing = false;
		listenError = "Couldn't play the audio for this article. Try Listen again in a moment.";
	}

	// The overlay is positioned from the word's own DOM range through Harbor's
	// existing source map, so the reader's DOM and its highlights are untouched.
	function repositionWord() {
		const data = reader;
		const el = articleEl;
		const wrap = readingWrapEl;
		if (!data || !el || !wrap || !activeWord) {
			wordBoxes = [];
			return;
		}
		if (!spanCache || spanCache.el !== el) {
			const mapped = indexed(el);
			if (mapped.text !== data.text) {
				spanCache = null;
				wordBoxes = [];
				return;
			}
			spanCache = { el, mapped };
		}
		const range = spanRange(spanCache.mapped, data.text, activeWord.start, activeWord.end);
		wordBoxes = range ? boxesForRange(range, wrap) : [];
	}

	$effect(() => {
		void activeWord;
		void articleEl;
		void readingWrapEl;
		void reader?.text;
		repositionWord();
	});

	$effect(() => {
		if (typeof window === 'undefined') return;
		const onResize = () => repositionWord();
		window.addEventListener('resize', onResize);
		return () => window.removeEventListener('resize', onResize);
	});

	onDestroy(() => {
		listenRun++;
		stopTicking();
		const audio = audioEl;
		if (audio) {
			audio.pause();
			audio.removeAttribute('src');
		}
	});

	async function load(itemId: string) {
		const seq = ++loadSeq;
		if (listening) stopListening();
		loading = true;
		problem = null;
		notice = null;
		reader = null;
		highlights = [];
		selection = null;
		editing = null;
		confirmingDelete = false;
		confirmingDetached = null;
		busy = false;
		try {
			const answer = await api.items.reader(itemId);
			if (seq !== loadSeq) return;
			reader = answer;
			highlights = answer.highlights;
			paintGen++;
		} catch (error) {
			if (seq !== loadSeq) return;
			problem = message(error);
		} finally {
			if (seq === loadSeq) loading = false;
		}
	}

	// Same-route navigation between `/reader/{id}` URLs reuses this component.
	$effect(() => {
		const itemId = id;
		if (!itemId) return;
		// untracked: the load reads listening to stop it, and tracking that would
		// make starting to listen look like a navigation and stop it again.
		untrack(() => {
			void load(itemId);
		});
	});

	// Paint the highlights the server placed against the text it sent. The
	// effect runs after the article DOM is in place, and again whenever the
	// highlights change.
	$effect(() => {
		void paintGen;
		const el = articleEl;
		const data = reader;
		if (!el || !data || !data.highlightable) return;
		paintHighlights(
			el,
			data.text,
			placed.map((hl) => ({
				id: hl.id,
				color: hl.color,
				start: hl.start ?? 0,
				end: hl.end ?? 0
			}))
		);
	});

	function anchorIn(el: HTMLElement): Range | null {
		const sel = window.getSelection();
		if (!sel || sel.rangeCount === 0 || sel.isCollapsed) return null;
		const range = sel.getRangeAt(0);
		if (!el.contains(range.commonAncestorContainer)) return null;
		return range;
	}

	function onSelectionChange() {
		const data = reader;
		const el = articleEl;
		if (!data || !data.highlightable || !el) return;
		const range = anchorIn(el);
		if (!range) {
			// Focus moving into the toolbar collapses the selection; the anchor
			// is already captured, so the toolbar stays.
			if (document.activeElement && toolbarEl?.contains(document.activeElement)) return;
			selection = null;
			return;
		}
		const anchor = anchorFromSelection(el, data.text, range);
		if (!anchor) {
			selection = null;
			return;
		}
		selection = anchor;
		const rect = range.getBoundingClientRect();
		const half = Math.min(130, Math.max(0, window.innerWidth / 2 - 12));
		toolbarAt = {
			top: Math.max(8, rect.top - 54),
			left: Math.min(Math.max(half, rect.left + rect.width / 2), Math.max(half, window.innerWidth - half))
		};
	}

	$effect(() => {
		document.addEventListener('selectionchange', onSelectionChange);
		return () => document.removeEventListener('selectionchange', onSelectionChange);
	});

	async function createHighlight(color: HighlightColor) {
		const data = reader;
		const anchor = selection;
		if (!data || !anchor || busy) return;
		busy = true;
		problem = null;
		try {
			const answer = await api.highlights.create(data.item.id, { ...anchor, color });
			highlights = [...highlights, answer.highlight];
			paintGen++;
			selection = null;
			window.getSelection()?.removeAllRanges();
			say(
				answer.highlight.detached
					? 'Saved. This passage has changed since the page was read, so it sits in the list below instead of on the text.'
					: 'Highlighted.'
			);
		} catch (error) {
			problem = message(error);
		} finally {
			busy = false;
		}
	}

	function openEditor(hl: Highlight) {
		confirmingDelete = false;
		selection = null;
		editing = { id: hl.id, quote: hl.quote, note: hl.note, color: hl.color };
	}

	function closeEditor() {
		editing = null;
		confirmingDelete = false;
	}

	$effect(() => {
		if (editing && editorNoteEl) editorNoteEl.focus();
	});

	async function saveEditor() {
		if (!editing || busy) return;
		busy = true;
		problem = null;
		try {
			const answer = await api.highlights.update(editing.id, { note: editing.note, color: editing.color });
			highlights = highlights.map((hl) => (hl.id === answer.highlight.id ? answer.highlight : hl));
			paintGen++;
			closeEditor();
			say('Saved.');
		} catch (error) {
			problem = message(error);
		} finally {
			busy = false;
		}
	}

	async function deleteHighlight(highlightId: string) {
		if (busy) return;
		busy = true;
		problem = null;
		try {
			await api.highlights.remove(highlightId);
			highlights = highlights.filter((hl) => hl.id !== highlightId);
			paintGen++;
			if (editing?.id === highlightId) closeEditor();
			confirmingDetached = null;
		} catch (error) {
			problem = message(error);
		} finally {
			busy = false;
		}
	}

	function highlightFromEvent(event: Event): Highlight | null {
		const target = event.target as HTMLElement | null;
		const mark = target?.closest?.('mark.hl[data-highlight-id]');
		if (!mark) return null;
		const found = highlights.find((hl) => hl.id === mark.getAttribute('data-highlight-id'));
		return found ?? null;
	}

	function onArticleClick(event: MouseEvent) {
		const hl = highlightFromEvent(event);
		if (hl) openEditor(hl);
	}

	function onArticleKeydown(event: KeyboardEvent) {
		if (event.key !== 'Enter' && event.key !== ' ') return;
		const hl = highlightFromEvent(event);
		if (!hl) return;
		event.preventDefault();
		openEditor(hl);
	}

	// Listeners go on the element rather than as template attributes: the
	// article DOM is rebuilt on every paint, and a container with click
	// handlers is not an interactive element of its own (the marks are).
	$effect(() => {
		const el = articleEl;
		if (!el) return;
		el.addEventListener('click', onArticleClick);
		el.addEventListener('keydown', onArticleKeydown);
		return () => {
			el.removeEventListener('click', onArticleClick);
			el.removeEventListener('keydown', onArticleKeydown);
		};
	});

	function onEditorKeydown(event: KeyboardEvent) {
		if (event.key === 'Escape') {
			event.preventDefault();
			closeEditor();
		}
	}

	function hostOf(url: string | null | undefined): string {
		if (!url) return '';
		try {
			return new URL(url).hostname.replace(/^www\./, '');
		} catch {
			return url;
		}
	}

	function day(iso: string): string {
		return new Date(iso).toLocaleDateString(undefined, {
			year: 'numeric',
			month: 'short',
			day: 'numeric'
		});
	}
</script>

<svelte:head>
	<title>{reader?.item.title || 'Reader'} — Harbor</title>
</svelte:head>

<div class="reader-page">
	<p class="breadcrumb">
		{#if reader}
			<a href={`/item/${reader.item.id}`}><Icon name="arrow-left" size={15} /> Item</a>
		{:else}
			<a href="/"><Icon name="arrow-left" size={15} /> Library</a>
		{/if}
	</p>

	{#if loading}
		<div class="empty"><p class="muted">Opening the reader…</p></div>
	{:else if !reader}
		<div class="empty">
			<h3>{problem ?? 'No such item.'}</h3>
			<p>It may have been purged, or the id is wrong.</p>
			<a class="btn" href="/">Back to the library</a>
		</div>
	{:else}
		{@const entry = reader.item}
		<header class="reader-head">
			<h1 class="reader-title">{entry.title || 'Untitled'}</h1>
			<div class="metaline">
				{#if entry.url}
					<a class="item-source" href={entry.url} target="_blank" rel="noreferrer">
						{hostOf(entry.url)}
						<Icon name="external-link" size={13} />
					</a>
					<i class="dot"></i>
				{/if}
				<span>Saved {day(entry.savedAt)}</span>
				{#if reader.listen}
					<button class="btn sm" type="button" aria-pressed={listening} onclick={toggleListening}>
						<Icon name={listening ? 'x' : 'play'} size={13} />
						{listening ? 'Stop listening' : 'Listen'}
					</button>
				{/if}
				{#if entry.url}
					<!-- Reading happens here; the page it came from is one click away. -->
					<a class="btn sm" href={entry.url} target="_blank" rel="noreferrer">
						<Icon name="external-link" size={13} /> Open original page
					</a>
				{/if}
			</div>
		</header>

		{#if problem}
			<p class="callout amb" role="status">{problem}</p>
		{:else if notice}
			<p class="callout ok" role="status">{notice}</p>
		{/if}

		{#if !reader.highlightable}
			<div class="callout amb" role="status">
				<Icon name="lock" size={15} />
				<span>
					This piece is view-only: highlighting is for articles with extracted text. The original
					page is still there to read.
				</span>
			</div>
		{:else}
			{#key paintGen}
				<!-- Sanitised on the server before it ever reaches here; painted from
				     the server's own resolved spans. Click or Enter on a highlight
				     opens its annotation. The Listen overlay is a sibling layer that
				     never edits this DOM, so highlights keep their own marks. -->
				<div class="reading-wrap" bind:this={readingWrapEl}>
					{#if listening}
						<div
							class="listen-word"
							aria-hidden="true"
							data-word-start={activeWord?.start ?? ''}
						>
							{#each wordBoxes as box, i (i)}
								<span
									class="listen-word-box"
									style:left={`${box.left}px`}
									style:top={`${box.top}px`}
									style:width={`${box.width}px`}
									style:height={`${box.height}px`}
								></span>
							{/each}
						</div>
					{/if}
					<div class="reading" bind:this={articleEl}>
						{@html reader.html}
					</div>
				</div>
			{/key}
		{/if}

		{#if selection}
			<div
				class="hl-toolbar"
				bind:this={toolbarEl}
				style:top={`${toolbarAt.top}px`}
				style:left={`${toolbarAt.left}px`}
				role="toolbar"
				aria-label="Highlight this selection"
			>
				{#each highlightColors as color (color)}
					<button
						type="button"
						class="hl-pick"
						aria-label={`Highlight in ${color}`}
						onclick={() => createHighlight(color)}
						disabled={busy}
					>
						<span class="hl-swatch hl-{color}" aria-hidden="true"></span>
						<span class="hl-pick-name">{color}</span>
					</button>
				{/each}
			</div>
		{/if}

		{#if highlights.length > 0}
			<section class="sec hl-list">
				<div class="eyebrow">Highlights</div>
				{#each highlights.filter((hl) => !hl.detached) as hl (hl.id)}
					<button type="button" class="hl-row" onclick={() => openEditor(hl)}>
						<span
							class="hl-dot hl-{hl.color}"
							class:hl-imported={hl.imported}
							aria-hidden="true"
						></span>
						<span class="hl-row-text">
							<span class="hl-quote">{hl.quote}</span>
							{#if hl.note}<span class="hl-note">{hl.note}</span>{/if}
							{#if hl.imported}<span class="hl-meta">Kept from your import</span>{/if}
						</span>
					</button>
				{/each}
			</section>
		{/if}

		{#if detached.length > 0}
			<section class="sec hl-list hl-detached">
				<div class="eyebrow">Couldn't place these</div>
				<p class="hint">The text around these highlights has changed since they were made.</p>
				{#each detached as hl (hl.id)}
					<div class="hl-row">
						<span class="hl-dot hl-{hl.color}" aria-hidden="true"></span>
						<span class="hl-row-text">
							<span class="hl-quote">{hl.quote}</span>
							{#if hl.note}<span class="hl-note">{hl.note}</span>{/if}
							<span class="hl-meta hl-reason">{hl.reason || 'The original text changed.'}</span>
						</span>
						{#if confirmingDetached === hl.id}
							<span class="hl-confirm">
								<button class="btn sm ghost" onclick={() => (confirmingDetached = null)}>Keep</button>
								<button class="btn sm danger" onclick={() => deleteHighlight(hl.id)} disabled={busy}>
									Delete
								</button>
							</span>
						{:else}
							<button
								type="button"
								class="btn sm ghost"
								aria-label={`Delete highlight: ${hl.quote}`}
								onclick={() => (confirmingDetached = hl.id)}
							>
								<Icon name="trash" size={14} />
							</button>
						{/if}
					</div>
				{/each}
			</section>
		{/if}

		{#if editing}
			<div
				class="hl-editor"
				role="dialog"
				aria-label="Annotation"
				tabindex="-1"
				onkeydown={onEditorKeydown}
			>
				<p class="hl-editor-quote">
					<mark class="hl hl-static hl-{editing.color}">{editing.quote}</mark>
				</p>
				<div class="hl-colors" role="group" aria-label="Colour">
					{#each highlightColors as color (color)}
						<button
							type="button"
							class="hl-pick"
							aria-pressed={editing.color === color}
							aria-label={`Colour: ${color}`}
							onclick={() => (editing && (editing.color = color))}
						>
							<span class="hl-swatch hl-{color}" aria-hidden="true"></span>
							<span class="hl-pick-name">{color}</span>
						</button>
					{/each}
				</div>
				<label class="field">
					<span>Annotation</span>
					<textarea
						class="ta"
						bind:value={editing.note}
						bind:this={editorNoteEl}
						rows={3}
						placeholder="What made this worth keeping?"
					></textarea>
				</label>
				<div class="hl-editor-actions">
					{#if confirmingDelete}
						<span class="dim">Delete this highlight?</span>
						<button class="btn sm ghost" onclick={() => (confirmingDelete = false)}>Cancel</button>
						<button class="btn sm danger" onclick={() => editing && deleteHighlight(editing.id)}
							disabled={busy}
						>
							Delete
						</button>
					{:else}
						<button class="btn pri" onclick={saveEditor} disabled={busy}>Save</button>
						<span class="sp"></span>
						<button class="btn ghost" onclick={() => (confirmingDelete = true)} disabled={busy}>
							<Icon name="trash" size={14} /> Delete
						</button>
						<button class="btn ghost" onclick={closeEditor}>Close</button>
					{/if}
				</div>
			</div>
		{/if}
	{/if}

	{#if listenShowDock}
		<div class="listen-dock glass" role="region" aria-label="Listen">
			{#if listenPreparing}
				<span class="listen-status" role="status">
					Preparing audio…{#if listenTotal > 0}{` `}{listenDone} of {listenTotal}{/if}
				</span>
				<span class="sp"></span>
				<button class="btn sm ghost" type="button" onclick={stopListening}>Stop listening</button>
			{:else if listenReady}
				<button
					class="btn sm pri"
					type="button"
					aria-label={playing ? 'Pause' : 'Play'}
					onclick={togglePlay}
				>
					<Icon name={playing ? 'pause' : 'play'} size={14} />
					<span>{playing ? 'Pause' : 'Play'}</span>
				</button>
				<span class="listen-time" aria-hidden="true">
					{formatClock(elapsedMs)} / {formatClock(listenDuration)}
				</span>
				<span class="sp"></span>
				<button class="btn sm ghost" type="button" onclick={stopListening}>Stop listening</button>
			{:else if listenError}
				<span class="listen-status" role="status">{listenError}</span>
				<span class="sp"></span>
				<button class="btn sm ghost" type="button" onclick={stopListening}>Close</button>
			{/if}
		</div>
		<audio
			bind:this={audioEl}
			preload="auto"
			onplay={onAudioPlay}
			onpause={onAudioPause}
			onended={onAudioEnded}
			onerror={onAudioError}
		></audio>
	{/if}
</div>
