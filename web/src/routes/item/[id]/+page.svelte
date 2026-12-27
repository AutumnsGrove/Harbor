<script lang="ts">
	// The item page: title, the kind picker, the model's summary, a per-kind panel
	// built on details_json, the owner's note, tags, highlights and provenance.
	// Media arrives with phase 6; nothing here pretends otherwise.
	import { goto } from '$app/navigation';
	import { page } from '$app/state';

	import { api, isApiError, type Highlight, type Item } from '#lib/api';
	import { coverRatio, seedOf } from '#lib/art';
	import { colorName } from '#lib/reader/colors';
	import { feelName } from '#lib/feel';
	import { kindIcons, kinds } from '#lib/kinds';

	import CoverArt from '../../../lib/components/CoverArt.svelte';
	import DetailsEditor from '../../../lib/components/DetailsEditor.svelte';
	import FeelPicker from '../../../lib/components/FeelPicker.svelte';
	import Icon from '../../../lib/components/Icon.svelte';
	import KindPanel from '../../../lib/components/KindPanel.svelte';
	import LinkBadge from '../../../lib/components/LinkBadge.svelte';
	import MediaGallery from '../../../lib/components/MediaGallery.svelte';
	import PictureControls from '../../../lib/components/PictureControls.svelte';
	import SummaryBlock from '../../../lib/components/SummaryBlock.svelte';
	import TranscriptPanel from '../../../lib/components/TranscriptPanel.svelte';

	const id = $derived(page.params.id ?? '');

	let item = $state<Item | null>(null);
	let title = $state('');
	let note = $state('');
	let kind = $state<Item['kind']>('article');
	let loading = $state(true);
	let saving = $state(false);
	let confirmingDelete = $state(false);
	let problem = $state<string | null>(null);
	let notice = $state<string | null>(null);
	let related = $state<Item[]>([]);
	let highlights = $state<Highlight[]>([]);
	let confirmingHighlight = $state<string | null>(null);
	let notePreview = $state(false);
	let previewHtml = $state('');
	let previewBusy = $state(false);
	let previewProblem = $state<string | null>(null);
	let highlightBusy = $state(false);
	let tagDraft = $state('');
	let tagSaving = $state(false);
	let tagProblem = $state<string | null>(null);
	// New mutations (tags, Read later) queue behind each other so two PATCHes
	// cannot resolve out of order and adopt a snapshot missing the other change.
	let mutationChain: Promise<void> = Promise.resolve();
	function enqueue(work: () => Promise<void>): Promise<void> {
		const next = mutationChain.then(work, work);
		mutationChain = next.catch(() => undefined);
		return next;
	}
	// Every load gets a sequence number; a late response for the previous item
	// (related cards navigate within this same route) is dropped.
	let loadSeq = 0;
	let titleEl = $state<HTMLTextAreaElement | null>(null);
	// The pencil opens the title for editing; Save stays on screen for as long as
	// it is open, not only once a letter has changed.
	let editingTitle = $state(false);
	let forceKind = $state<'' | 'fetch' | 'summarize'>('');
	let noticeTimer: ReturnType<typeof setTimeout> | undefined;

	// The art column: the page's own cover when it has one, otherwise the painted
	// cover feel (plans/15). Same seed as the card, so the shape matches the thing
	// you clicked; the picker under it changes the model's pick in one tap.
	let coverFailed = $state(false);
	const seed = $derived(seedOf(id));
	const ratio = $derived(coverRatio(item?.kind ?? 'article', seed));

	// Notes and posts are text, and the feed already shows them as text cards
	// (Card.svelte's isText), so their page has no art column: the words are it.
	const solo = $derived(item?.kind === 'note' || item?.kind === 'tweet');

	// A confirmation is not a permanent label: it fades so the page is not left
	// saying "Saved." twenty minutes later.
	function say(message: string) {
		notice = message;
		clearTimeout(noticeTimer);
		noticeTimer = setTimeout(() => (notice = null), 4000);
	}

	// The title is a textarea so a long one wraps instead of clipping; it has to
	// be told its height on every change, including the first load.
	$effect(() => {
		void title;
		if (!titleEl) return;
		titleEl.style.height = 'auto';
		titleEl.style.height = `${titleEl.scrollHeight}px`;
	});

	const dirty = $derived(
		item !== null && (title !== item.title || note !== item.note || kind !== item.kind)
	);

	function message(error: unknown): string {
		if (isApiError(error)) return error.message;
		return error instanceof Error ? error.message : 'Something went wrong.';
	}

	// An edit made elsewhere on the page (a picture, the details form) brings back
	// a fresh row. Keep what is typed in the title, note and kind when it is unsaved.
	function refresh(next: Item, message: string) {
		const keep = dirty;
		item = next;
		coverFailed = false;
		if (!keep) {
			title = next.title;
			note = next.note;
			kind = next.kind;
		}
		problem = null;
		say(message);
	}

	function startTitleEdit() {
		editingTitle = true;
		titleEl?.focus();
		titleEl?.select();
	}

	function cancelEdits() {
		if (!item) return;
		title = item.title;
		note = item.note;
		kind = item.kind;
		editingTitle = false;
		problem = null;
	}

	function adopt(next: Item) {
		editingTitle = false;
		item = next;
		title = next.title;
		note = next.note;
		kind = next.kind;
	}

	async function load(itemId: string) {
		const seq = ++loadSeq;
		// Same-route navigation reuses this component, so per-item UI state
		// from the previous item is cleared here too.
		problem = null;
		related = [];
		highlights = [];
		confirmingHighlight = null;
		notePreview = false;
		previewHtml = '';
		previewProblem = null;
		previewBusy = false;
		coverFailed = false;
		editingTitle = false;
		confirmingDelete = false;
		notice = null;
		tagDraft = '';
		tagProblem = null;
		tagSaving = false;
		saving = false;
		try {
			const answer = await api.items.get(itemId);
			if (seq !== loadSeq) return;
			adopt(answer.item);
			// The related row is quiet and optional: a missing semantic index
			// (or an empty one) leaves it out rather than showing an error.
			api.items
				.related(answer.item.id)
				.then((res) => {
					if (seq === loadSeq) related = res.items;
				})
				.catch(() => {
					if (seq === loadSeq) related = [];
				});
			// Highlights come back placed against the item's current text, so the
			// list can sort by position; a failure is a quiet empty section.
			api.highlights
				.list(answer.item.id)
				.then((res) => {
					if (seq === loadSeq) highlights = res.highlights;
				})
				.catch(() => {
					if (seq === loadSeq) highlights = [];
				});
			// The callout says what can be done; the Go error is a diagnostic and belongs
			// in the console, not on the page (#107).
			if (answer.item.state === 'failed' && answer.item.lastError) {
				console.warn(`harbor: ${answer.item.id} needs another read: ${answer.item.lastError}`);
			}
		} catch (error) {
			if (seq !== loadSeq) return;
			problem = message(error);
			item = null;
		} finally {
			if (seq === loadSeq) loading = false;
		}
	}

	function manualTags(): string[] {
		return (item?.tags ?? []).filter((name) => item?.tagSources?.[name] === 'manual');
	}

	async function saveManualTags(next: string[]) {
		if (!item || tagSaving) return;
		const target = item.id;
		const seq = loadSeq;
		tagSaving = true;
		tagProblem = null;
		try {
			await enqueue(async () => {
				if (seq !== loadSeq || item?.id !== target) return;
				const answer = await api.items.update(target, { tags: next });
				if (seq !== loadSeq || item?.id !== target) return;
				item = answer.item;
			});
		} catch (error) {
			if (seq === loadSeq && item?.id === target) tagProblem = message(error);
		} finally {
			if (seq === loadSeq) tagSaving = false;
		}
	}

	function addTag() {
		const name = tagDraft.trim();
		if (!name) return;
		tagDraft = '';
		void saveManualTags([...manualTags(), name]);
	}

	function removeTag(name: string) {
		void saveManualTags(manualTags().filter((tag) => tag !== name));
	}

	async function toggleReadLater() {
		if (!item) return;
		const target = item.id;
		const seq = loadSeq;
		try {
			await enqueue(async () => {
				if (seq !== loadSeq || item?.id !== target) return;
				const answer = await api.items.update(target, { readLater: !(item.readLater ?? false) });
				if (seq !== loadSeq || item?.id !== target) return;
				item = answer.item;
			});
		} catch (error) {
			if (seq === loadSeq && item?.id === target) problem = message(error);
		}
	}

	async function save() {
		if (!item || saving || !(dirty || editingTitle)) return;
		if (!dirty) {
			editingTitle = false;
			return;
		}
		const target = item.id;
		const seq = loadSeq;
		saving = true;
		problem = null;
		notice = null;
		try {
			await enqueue(async () => {
				if (seq !== loadSeq || item?.id !== target) return;
				const answer = await api.items.update(target, { title, note, kind });
				if (seq !== loadSeq || item?.id !== target) return;
				adopt(answer.item);
				say('Saved.');
			});
		} catch (error) {
			if (seq === loadSeq && item?.id === target) problem = message(error);
		} finally {
			if (seq === loadSeq) saving = false;
		}
	}

	// Fetch again and Summarize again force an item the queue called ready back
	// through the pipeline. Poll until it leaves the queue, then adopt the row;
	// refresh keeps any unsaved title/note typing the person has in the form.
	async function force(kind: 'fetch' | 'summarize') {
		if (!item || saving || forceKind) return;
		const target = item.id;
		const seq = loadSeq;
		forceKind = kind;
		problem = null;
		try {
			const answer =
				kind === 'fetch' ? await api.items.fetch(target) : await api.items.summarize(target);
			if (seq !== loadSeq || item?.id !== target) return;
			item = answer.item;
			say(kind === 'fetch' ? 'Reading the page again…' : 'Writing a new summary…');
			for (let i = 0; i < 40; i++) {
				await new Promise((resolve) => setTimeout(resolve, 1500));
				if (seq !== loadSeq || item?.id !== target) return;
				const next = await api.items.get(target);
				if (seq !== loadSeq || item?.id !== target) return;
				if (next.item.state !== 'queued' && next.item.state !== 'enriching') {
					saving = true;
					try {
						refresh(
							next.item,
							next.item.state === 'failed'
								? 'Harbor still could not read this page.'
								: kind === 'fetch'
									? 'Read again.'
									: 'Summary updated.'
						);
					} finally {
						saving = false;
					}
					return;
				}
			}
			say('Still working in the background; it will finish on its own.');
		} catch (error) {
			if (seq === loadSeq && item?.id === target) problem = message(error);
		} finally {
			forceKind = '';
		}
	}

	async function remove() {
		if (!item || saving) return;
		const target = item.id;
		const seq = loadSeq;
		saving = true;
		problem = null;
		try {
			await enqueue(async () => {
				if (seq !== loadSeq || item?.id !== target) return;
				await api.items.remove(target);
				if (seq !== loadSeq || item?.id !== target) return;
				await goto('/');
			});
		} catch (error) {
			if (seq === loadSeq && item?.id === target) problem = message(error);
		} finally {
			if (seq === loadSeq) saving = false;
		}
	}

	// Issue #76: a walled or dead save is filed, not failed, so this is the one
	// way to ask again — a wall that has lifted, or a link that came back. The
	// server clears the marker and the verdict, and the loop re-reads it.
	async function retry() {
		if (!item || saving) return;
		const target = item.id;
		const seq = loadSeq;
		saving = true;
		problem = null;
		try {
			await enqueue(async () => {
				if (seq !== loadSeq || item?.id !== target) return;
				const answer = await api.items.retry(target);
				if (seq !== loadSeq || item?.id !== target) return;
				adopt(answer.item);
				say('Queued for another read.');
			});
		} catch (error) {
			if (seq === loadSeq && item?.id === target) problem = message(error);
		} finally {
			if (seq === loadSeq) saving = false;
		}
	}

	async function restore() {
		if (!item || saving) return;
		const target = item.id;
		const seq = loadSeq;
		saving = true;
		problem = null;
		try {
			await enqueue(async () => {
				if (seq !== loadSeq || item?.id !== target) return;
				const answer = await api.items.restore(target);
				if (seq !== loadSeq || item?.id !== target) return;
				adopt(answer.item);
				confirmingDelete = false;
				say('Restored to the library.');
			});
		} catch (error) {
			if (seq === loadSeq && item?.id === target) problem = message(error);
		} finally {
			if (seq === loadSeq) saving = false;
		}
	}

	// The note preview renders what the editor holds through the reader's
	// sanitiser, so a toggle shows the Markdown before it is saved.
	async function toggleNotePreview() {
		if (notePreview) {
			notePreview = false;
			return;
		}
		const seq = loadSeq;
		notePreview = true;
		previewBusy = true;
		previewProblem = null;
		try {
			const answer = await api.notes.preview(note);
			if (seq !== loadSeq) return;
			previewHtml = answer.html;
		} catch (error) {
			if (seq !== loadSeq) return;
			previewHtml = '';
			previewProblem = message(error);
		} finally {
			if (seq === loadSeq) previewBusy = false;
		}
	}

	// Placed highlights in text order, then the imported ones (which have a
	// quote but no span to sort on) after them; detached ones live in their own
	// group below.
	function placedHighlights(): Highlight[] {
		return highlights
			.filter((hl) => !hl.detached)
			.sort((a, b) => (a.start ?? Number.MAX_SAFE_INTEGER) - (b.start ?? Number.MAX_SAFE_INTEGER));
	}

	function detachedHighlights(): Highlight[] {
		return highlights.filter((hl) => hl.detached);
	}

	async function deleteHighlight(highlightId: string) {
		if (highlightBusy || !item) return;
		const target = item.id;
		const seq = loadSeq;
		highlightBusy = true;
		try {
			await enqueue(async () => {
				if (seq !== loadSeq || item?.id !== target) return;
				await api.highlights.remove(highlightId);
				if (seq !== loadSeq || item?.id !== target) return;
				highlights = highlights.filter((hl) => hl.id !== highlightId);
				confirmingHighlight = null;
			});
		} catch (error) {
			if (seq === loadSeq && item?.id === target) problem = message(error);
		} finally {
			if (seq === loadSeq) highlightBusy = false;
		}
	}

	function hostOf(url: string | null): string {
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

	function when(iso: string): string {
		return new Date(iso).toLocaleString(undefined, {
			year: 'numeric',
			month: 'short',
			day: 'numeric',
			hour: '2-digit',
			minute: '2-digit'
		});
	}
	// Related cards navigate between `/item/{id}` URLs, which reuses this
	// component; reload whenever the route id changes rather than only on mount.
	$effect(() => {
		const itemId = id;
		if (!itemId) return;
		loading = true;
		void load(itemId);
	});
</script>

<svelte:head>
	<title>{item ? item.title || 'Item' : 'Item'} — Harbor</title>
</svelte:head>

<div class="item-page">
	<p class="breadcrumb">
		<a href="/"><Icon name="arrow-left" size={15} /> Library</a>
	</p>

	{#if loading}
		<div class="empty"><p class="muted">Opening the item…</p></div>
	{:else if !item}
		<div class="empty">
			<h3>{problem ?? 'No such item.'}</h3>
			<p>It may have been purged, or the id is wrong.</p>
			<a class="btn" href="/">Back to the library</a>
		</div>
	{:else if item}
		{@const entry = item}
		{#if entry.deletedAt}
			<div class="callout amb banner" role="status">
				<Icon name="trash" size={16} />
				<span>This item is in Recently deleted. It is hidden from the library until restored.</span>
				<button class="btn sm" onclick={restore} disabled={saving}>Restore</button>
			</div>
		{/if}

		<div class="hero" class:solo>
		{#if !solo && !(entry.kind === 'image' && (entry.media?.length ?? 0) > 0)}
		<div class="hero-art" style:--ratio={ratio}>
			{#if entry.cover && !coverFailed}
				<!-- The same stored cover the card uses (#49), cropped to the
				     proportion the card chose. A failure falls back to the art. -->
				<img
					class="item-cover"
					src={`/api/items/${entry.id}/cover?v=${entry.cover}`}
					alt=""
					width="1200"
					height="900"
					decoding="async"
					onerror={() => (coverFailed = true)}
				/>
			{:else}
				<div class="item-art" aria-hidden="true">
					<CoverArt id={entry.id} coverFeel={entry.coverFeel} />
				</div>
				<FeelPicker
					id={entry.id}
					coverFeel={entry.coverFeel}
					onpick={(key) => {
						if (item) item = { ...item, coverFeel: key };
						say(`Cover feel: ${feelName(key)}`);
					}}
				/>
			{/if}
		</div>
		{/if}

		<div class="hero-main">
		<div class="titlerow">
			<textarea
				class="in item-title"
				bind:value={title}
				bind:this={titleEl}
				rows={1}
				aria-label="Title"
				placeholder={solo ? 'Add a title (optional)' : 'Untitled'}
				onfocus={() => (editingTitle = true)}
			></textarea>
			<button
				class="titleedit"
				type="button"
				aria-label="Edit the title"
				onclick={startTitleEdit}
			>
				<Icon name="pencil" size={16} />
			</button>
		</div>

		<div class="metaline">
			<label class="kindpick">
				<Icon name={kindIcons[entry.kind]} size={14} />
				<select bind:value={kind} aria-label="Kind">
					{#each kinds as option (option.value)}
						<option value={option.value}>{option.label}</option>
					{/each}
				</select>
			</label>
			{#if entry.url}
				<a class="item-source" href={entry.url} target="_blank" rel="noreferrer">
					{hostOf(entry.url)}
					<Icon name="external-link" size={13} />
				</a>
				<i class="dot"></i>
			{/if}
			<span>Saved {day(entry.savedAt)}</span>
			<button
				class="pill amb pillbtn"
				type="button"
				aria-pressed={entry.readLater ?? false}
				onclick={toggleReadLater}
			>
				<Icon name="clock" size={13} /> {entry.readLater ? 'Read later' : 'Add to Read later'}
			</button>
			{#if entry.state === 'failed'}
				<span class="pill amb"><Icon name="alert" size={13} /> Not read</span>
			{:else if entry.walled}
				<span class="pill amb"><Icon name="lock" size={13} /> Behind a wall</span>
			{:else if entry.linkStatus === 'dead' || entry.paywalled || entry.linkStatus === 'error'}
				<LinkBadge
					item={entry}
					class="pill amb"
					icon={entry.paywalled && entry.linkStatus !== 'dead' ? 'lock' : 'alert'}
				/>
				{#if entry.linkStatus === 'dead' && entry.archive?.updatedAt}
					<span class="archived-on">archived on {day(entry.archive.updatedAt)}</span>
				{/if}
			{/if}
		</div>

		{#if entry.state === 'failed'}
			<p class="callout amb" role="status">
				<Icon name="alert" size={15} />
				<span>
					The page was not read, so there is no summary or tags. The save and your note are kept;
					you can try again from the library.
				</span>
			</p>
		{:else if entry.walled || entry.linkStatus === 'dead'}
			<!-- Filed without its page, which is not a failure (issue #76): the row
			     keeps what the save carried, and this says what it does not have. -->
			<p class="callout amb" role="status">
				<Icon name="alert" size={15} />
				<span>
					{entry.walled
						? entry.kind === 'video'
							? 'This site would not serve the video’s page to Harbor, so there is no summary or tags. Its title is kept, plus its channel and picture when the site offers them publicly.'
							: 'This site would not serve the page to Harbor, so there is no summary or tags. The title and your note are kept.'
						: 'The page is gone, so there is no summary or tags. The title, your note and the link are kept.'}
				</span>
			</p>
		{/if}

		{#if problem}
			<p class="callout amb" role="status">{problem}</p>
		{:else if notice}
			<p class="callout ok" role="status">{notice}</p>
		{/if}

		<div class="actions">
			{#if dirty || editingTitle}
				<button class="btn pri" onclick={save} disabled={saving}>
					{saving ? 'Saving…' : 'Save changes'}
				</button>
				<button class="btn ghost" onclick={cancelEdits} disabled={saving}>Cancel</button>
			{/if}
			{#if entry.readable}
				<!-- Reading happens here: an article with extracted text opens in
				     the reader, where its highlights are. Primary until there are
				     edits to save, then Save takes over. -->
				<a class="btn" class:pri={!dirty} href={`/reader/${entry.id}`}>
					<Icon name="book" /> Read
				</a>
			{/if}
			{#if entry.url}
				<a class="btn" href={entry.url} target="_blank" rel="noreferrer">
					<Icon name="external-link" /> Open original
				</a>
			{/if}
			{#if entry.archive && (entry.archive.html || entry.archive.screenshot)}
				<a class="btn" href={`/archive/${entry.id}`}>
					<Icon name="file-text" /> Archive
				</a>
			{/if}
			<span class="sp"></span>

			{#if entry.walled || entry.linkStatus === 'dead'}
				<button class="btn ghost" onclick={retry} disabled={saving}>
					<Icon name="refresh" /> Try again
				</button>
			{/if}
			{#if confirmingDelete && !entry.deletedAt}
				<span class="dim">Move to Recently deleted?</span>
				<button class="btn ghost" onclick={() => (confirmingDelete = false)}>Cancel</button>
				<button class="btn danger" onclick={remove} disabled={saving}>Delete</button>
			{:else if !entry.deletedAt}
				<button class="btn ghost" onclick={() => (confirmingDelete = true)} disabled={saving}>
					<Icon name="trash" /> Delete
				</button>
			{/if}
		</div>

		<SummaryBlock summary={entry.summary} />

		<MediaGallery item={entry} onchange={refresh} onproblem={(text) => (problem = text)} />

		<KindPanel kind={entry.kind} details={entry.details} />

		<TranscriptPanel
			id={entry.id}
			url={entry.url}
			transcriptState={entry.transcriptState}
			lang={entry.transcriptLang}
		/>

		<!-- For a note the text is the item, so it is the page: large, in place. -->
		<div class="field note-field" class:bignote={solo}>
			<div class="note-head">
				<span class="note-label" class:sr={solo}>Your note</span>
				<button
					type="button"
					class="btn sm ghost note-toggle"
					aria-pressed={notePreview}
					onclick={toggleNotePreview}
					disabled={previewBusy}
				>
					{notePreview ? 'Write' : 'Preview'}
				</button>
			</div>
			{#if notePreview}
				<div class="note-preview" role="region" aria-label="Note preview" aria-busy={previewBusy}>
					{#if previewBusy}
						<p class="hint">Rendering…</p>
					{:else if previewProblem}
						<p class="hint" role="alert">{previewProblem}</p>
					{:else if previewHtml}
						{@html previewHtml}
					{:else}
						<p class="hint">Nothing to preview yet.</p>
					{/if}
				</div>
			{:else}
				<textarea
					class="ta"
					bind:value={note}
					aria-label="Your note"
					placeholder={solo ? 'Write something' : 'Anything worth remembering'}
				></textarea>
			{/if}
		</div>

		{#if highlights.length > 0}
			<section class="sec hl-list">
				<div class="eyebrow">Highlights</div>
				{#each placedHighlights() as hl (hl.id)}
					<a class="hl-row" href={`/reader/${entry.id}`}>
						<span
							class="hl-dot hl-{hl.color}"
							class:hl-imported={hl.imported}
							aria-hidden="true"
						></span>
						<span class="hl-row-text">
							<span class="hl-quote"
								>{#if !hl.imported}<span class="sr-only">{colorName(hl.color)} highlight: </span
									>{/if}{hl.quote}</span
							>
							{#if hl.note}<span class="hl-note">{hl.note}</span>{/if}
							{#if hl.imported}<span class="hl-meta">Kept from your import</span>{/if}
						</span>
					</a>
				{/each}
				{#if detachedHighlights().length > 0}
					<div class="hl-detached">
						<div class="eyebrow">Couldn't place these</div>
						<p class="hint">The text around these highlights has changed since they were made.</p>
						{#each detachedHighlights() as hl (hl.id)}
							<div class="hl-row">
								<span class="hl-dot hl-{hl.color}" aria-hidden="true"></span>
								<span class="hl-row-text">
									<span class="hl-quote"
										>{#if !hl.imported}<span class="sr-only">{colorName(hl.color)} highlight: </span
											>{/if}{hl.quote}</span
									>
									{#if hl.note}<span class="hl-note">{hl.note}</span>{/if}
									<span class="hl-meta hl-reason">{hl.reason || 'The original text changed.'}</span>
								</span>
								{#if confirmingHighlight === hl.id}
									<span class="hl-confirm">
										<button class="btn sm ghost" onclick={() => (confirmingHighlight = null)}>Keep</button>
										<button
											class="btn sm danger"
											onclick={() => deleteHighlight(hl.id)}
											disabled={highlightBusy}>Delete</button
										>
									</span>
								{:else}
									<button
										type="button"
										class="btn sm ghost"
										aria-label={`Delete highlight: ${hl.quote}`}
										onclick={() => (confirmingHighlight = hl.id)}
									>
										<Icon name="trash" size={14} />
									</button>
								{/if}
							</div>
						{/each}
					</div>
				{/if}
			</section>
		{/if}

		<section class="sec">
			<div class="eyebrow">Tags</div>
			{#if entry.tags?.length}
				<div class="tag-edit">
					{#each entry.tags as name (name)}
						<span class="tag-chip" class:ai={entry.tagSources?.[name] === 'ai'}>
							{name}
							{#if entry.tagSources?.[name] === 'manual'}
								<button
									class="tag-x"
									type="button"
									aria-label={`Remove ${name}`}
									onclick={() => removeTag(name)}
									disabled={tagSaving}>×</button
								>
							{/if}
						</span>
					{/each}
				</div>
			{:else}
				<p class="hint">
					{entry.state === 'failed'
						? 'No tags: the page was not read, so none were added.'
						: entry.walled || entry.linkStatus === 'dead'
							? 'No tags: the page could not be read, so none were added.'
							: 'No tags yet. They arrive with the summary.'}
				</p>
			{/if}
			<form class="tag-add" onsubmit={(event) => (event.preventDefault(), addTag())}>
				<input
					class="input sm"
					bind:value={tagDraft}
					placeholder="Add a tag…"
					aria-label="Add a tag"
					autocomplete="off"
				/>
				<button class="btn sm" type="submit" disabled={tagSaving || !tagDraft.trim()}>Add</button>
			</form>
			{#if tagProblem}<p class="hint" role="alert">{tagProblem}</p>{/if}
		</section>

		{#if related.length > 0}
			<section class="sec">
				<div class="eyebrow">Related</div>
				<div class="related-row">
					{#each related as rel (rel.id)}
						<a class="related-card" href={`/item/${rel.id}`}>
							<span class="related-kind">{rel.kind}</span>
							<strong>{rel.title || rel.url || 'Untitled'}</strong>
						</a>
					{/each}
				</div>
			</section>
		{/if}

		<section class="sec">
			<div class="eyebrow">Details</div>
			<dl class="prov">
				{#if entry.url}
					<dt>Address</dt>
					<dd>{entry.url}</dd>
				{/if}
				<dt>Saved</dt>
				<dd>{when(entry.savedAt)}, via {entry.source}</dd>
				{#if entry.createdAt !== entry.savedAt}
					<dt>Original</dt>
					<dd>{when(entry.createdAt)}</dd>
				{/if}
				{#if entry.deletedAt}
					<dt>Status</dt>
					<dd>In Recently deleted</dd>
				{/if}
			</dl>
			<DetailsEditor item={entry} onsaved={refresh} />
			{#if !solo}
				<PictureControls
					item={entry}
					onchange={refresh}
					onproblem={(text) => (problem = text)}
				/>
			{/if}

			{#if !entry.localImage}
				<div class="item-actions" role="group" aria-label="Read again">
					<div class="eyebrow">Read again</div>
					<p class="hint">
						Use when the page failed or a field is missing. Your own edits are kept.
					</p>
					<div class="row wrap">
						{#if entry.url}
							<button
								class="btn sm"
								type="button"
								onclick={() => force('fetch')}
								disabled={Boolean(forceKind) || saving || entry.state === 'queued' || entry.state === 'enriching'}
							>
								<Icon name="refresh" size={14} />
								{forceKind === 'fetch' ? 'Fetching…' : 'Fetch page again'}
							</button>
						{/if}
						<button
							class="btn sm"
							type="button"
							onclick={() => force('summarize')}
							disabled={Boolean(forceKind) || saving || entry.state === 'queued' || entry.state === 'enriching'}
						>
							<Icon name="sparkles" size={14} />
							{forceKind === 'summarize' ? 'Summarizing…' : 'Summarize again'}
						</button>
					</div>
				</div>
			{/if}
		</section>
		</div>
		</div>
	{/if}
</div>
