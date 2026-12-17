<script lang="ts">
	// Settings → Spaces: list, create, edit and delete rule-driven Spaces. The
	// live count comes from POST /api/spaces/preview, the real evaluator. Phase 14
	// adds the shelf's group and the curated icon key to the editor.
	import { onMount } from 'svelte';
	import { page } from '$app/state';

	import {
		api,
		type SearchSpaceRule,
		type Space,
		type SpaceGroup,
		type SpaceKind,
		type SpaceSuggestion
	} from '#lib/api';
	import Icon from '../../../lib/components/Icon.svelte';

	// The curated Space icon set (plans/14-quiet-chrome.md). Unknown stored keys
	// are accepted by the server and fall back to the folder here.
	const SPACE_ICONS = [
		'folder', 'clock', 'calendar', 'newspaper', 'play', 'book-open', 'utensils', 'chef-hat',
		'server', 'cpu', 'file-text', 'compass', 'layers', 'lightbulb', 'star', 'heart', 'tag',
		'music', 'film', 'image', 'map-pin', 'shopping-bag', 'message-circle', 'mic', 'globe',
		'monitor', 'sparkles', 'coffee', 'palette', 'gamepad-2'
	];
	const KNOWN_ICONS = new Set(SPACE_ICONS);

	let spaces = $state<Space[]>([]);
	let groups = $state<SpaceGroup[]>([]);
	let newIcon = $state('folder');
	let newGroupId = $state('');
	let editIcon = $state('folder');
	let editGroupId = $state('');

	let problem = $state<string | null>(null);
	const sampleRule = '{\n  "kinds": ["article", "paper"],\n  "within_days": 90\n}';
	let newName = $state('');
	let newKind = $state<SpaceKind>('auto');
	let newRule = $state(sampleRule);
	let preview = $state<number | null>(null);
	let editing = $state<string | null>(null);
	let editName = $state('');
	let editRule = $state('');
	let editPreview = $state<number | null>(null);
	let busy = $state(false);
	let suggestions = $state<SpaceSuggestion[]>([]);
	let suggestionNames = $state<Record<string, string>>({});

	function parseRule(raw: string): SearchSpaceRule | null {
		try {
			const value: unknown = JSON.parse(raw || '{}');
			if (value && typeof value === 'object' && !Array.isArray(value)) return value as SearchSpaceRule;
		} catch {
			// fall through to the message below
		}
		return null;
	}
	function fail(error: unknown) {
		problem = error instanceof Error ? error.message : 'Something went wrong.';
	}

	async function reload() {
		try {
			const answer = await api.spaces.list();
			spaces = answer.spaces;
			groups = answer.groups;
		} catch (error) {
			fail(error);
		}
	}

	async function loadSuggestions() {
		try {
			suggestions = (await api.suggestions.list()).suggestions;
		} catch {
			suggestions = [];
		}
	}

	async function acceptSuggestion(sg: SpaceSuggestion) {
		const name = (suggestionNames[sg.id] ?? '').trim();
		if (!name) return;
		busy = true;
		problem = null;
		try {
			await api.suggestions.accept(sg.id, name);
			delete suggestionNames[sg.id];
			await Promise.all([reload(), loadSuggestions()]);
		} catch (error) {
			fail(error);
		} finally {
			busy = false;
		}
	}

	async function dismissSuggestion(sg: SpaceSuggestion) {
		busy = true;
		problem = null;
		try {
			await api.suggestions.dismiss(sg.id);
			await loadSuggestions();
		} catch (error) {
			fail(error);
		} finally {
			busy = false;
		}
	}

	async function runPreview() {
		const rule = parseRule(newRule);
		if (!rule) {
			problem = 'The rule is not a JSON object.';
			return;
		}
		problem = null;
		try {
			preview = (await api.spaces.preview(rule)).count;
		} catch (error) {
			preview = null;
			fail(error);
		}
	}

	async function create() {
		if (!newName.trim()) {
			problem = 'A Space needs a name.';
			return;
		}
		const rule = parseRule(newRule);
		if (newKind !== 'manual' && !rule) {
			problem = 'The rule is not a JSON object.';
			return;
		}
		busy = true;
		problem = null;
		try {
			await api.spaces.create({
				name: newName.trim(),
				kind: newKind,
				rule: rule ?? {},
				icon: newIcon,
				groupId: newGroupId || null
			});
			newName = '';
			newRule = sampleRule;
			newIcon = 'folder';
			newGroupId = '';
			preview = null;
			await reload();
		} catch (error) {
			fail(error);
		} finally {
			busy = false;
		}
	}

	function startEdit(space: Space) {
		editing = space.id;
		editName = space.name;
		editRule = JSON.stringify(space.rule, null, 2);
		editPreview = null;
		editIcon = KNOWN_ICONS.has(space.icon ?? '') ? (space.icon as string) : space.icon || 'folder';
		editGroupId = space.groupId ?? '';
	}

	async function saveEdit(space: Space) {
		const rule = parseRule(editRule);
		if (!rule) {
			problem = 'The rule is not a JSON object.';
			return;
		}
		busy = true;
		problem = null;
		try {
			await api.spaces.update(space.id, {
				name: editName.trim(),
				rule,
				icon: editIcon,
				groupId: editGroupId || null
			});
			editing = null;
			await reload();
		} catch (error) {
			fail(error);
		} finally {
			busy = false;
		}
	}

	async function previewEdit() {
		const rule = parseRule(editRule);
		if (!rule) {
			problem = 'The rule is not a JSON object.';
			return;
		}
		try {
			editPreview = (await api.spaces.preview(rule)).count;
		} catch (error) {
			editPreview = null;
			fail(error);
		}
	}

	async function remove(space: Space) {
		busy = true;
		problem = null;
		try {
			await api.spaces.remove(space.id);
			await reload();
		} catch (error) {
			fail(error);
		} finally {
			busy = false;
		}
	}

	onMount(() => {
		void reload().then(() => {
			const requestedGroup = page.url.searchParams.get('group');
			if (requestedGroup && groups.some((group) => group.id === requestedGroup)) {
				newGroupId = requestedGroup;
			}
			const requestedEdit = page.url.searchParams.get('edit');
			if (requestedEdit) {
				const space = spaces.find((entry) => entry.id === requestedEdit);
				if (space && !space.slug) startEdit(space);
			}
		});
		void loadSuggestions();
	});
</script>

<svelte:head>
	<title>Spaces — Harbor</title>
</svelte:head>

<div class="page narrow">
	<p class="breadcrumb"><a href="/"><Icon name="arrow-left" size={15} /> Library</a></p>
	<header class="pagehead">
		<h1 class="h1">Spaces</h1>
		<p class="lead">Rule-driven views of the library. manual Spaces are filled by hand; auto and saved evaluate their rule live.</p>
	</header>

	{#if problem}
		<p class="callout amb" role="alert">{problem}</p>
	{/if}

	<section class="sec">
		<div class="eyebrow">New Space</div>
		<label class="field">
			<span>Name</span>
			<input class="input" bind:value={newName} placeholder="Long reads" />
		</label>
		<label class="field">
			<span>Kind</span>
			<select class="input" bind:value={newKind}>
				<option value="auto">Auto — evaluates its rule live</option>
				<option value="saved">Saved — an explicit rule</option>
				<option value="manual">Manual — hand-curated</option>
			</select>
		</label>
		<div class="editrow">
			<label class="field">
				<span>Group</span>
				<select class="input" bind:value={newGroupId} aria-label="Group">
					<option value="">Ungrouped</option>
					{#each groups as group (group.id)}
						<option value={group.id}>{group.name}</option>
					{/each}
				</select>
				<span class="hint">The heading it sits under on the Spaces list and the sidebar.</span>
			</label>
			<div class="field">
				<span>Icon</span>
				<div class="icon-pick" role="group" aria-label="Icon">
					{#each SPACE_ICONS as icon (icon)}
						<button
							type="button"
							class="icon-opt"
							aria-pressed={newIcon === icon}
							aria-label={icon}
							title={icon}
							onclick={() => (newIcon = icon)}
						>
							<Icon name={icon} size={17} />
						</button>
					{/each}
				</div>
			</div>
		</div>
		{#if newKind !== 'manual'}
			<label class="field">
				<span>Rule (JSON)</span>
				<textarea class="ta" rows="5" bind:value={newRule} spellcheck="false"></textarea>
			</label>
			<p class="hint">
				Fields: tags_all, tags_any, kinds, sources, within_days, after, before, text, similar_to_item.
				{#if preview !== null}· <strong>{preview}</strong> item{preview === 1 ? '' : 's'} match{preview === 1 ? 'es' : ''} now{/if}
			</p>
		{/if}
		<div class="row">
			{#if newKind !== 'manual'}
				<button class="btn" type="button" onclick={runPreview}>Preview count</button>
			{/if}
			<button class="btn pri" type="button" onclick={create} disabled={busy}>Create Space</button>
		</div>
	</section>

	{#if suggestions.length > 0}
		<section class="sec">
			<div class="eyebrow">Suggested Spaces</div>
			<p class="hint">Patterns from the last 30 days. Nothing becomes a Space until you name it and keep it.</p>
			{#each suggestions as sg (sg.id)}
				<div class="sset">
					<div class="row wrap">
						<div class="grow">
							<strong>{sg.label}</strong>
							<span class="dim"> · {JSON.stringify(sg.rule)}</span>
						</div>
						<input
							class="input sm"
							placeholder="Name it…"
							value={suggestionNames[sg.id] ?? ''}
							oninput={(event) =>
								(suggestionNames[sg.id] = (event.currentTarget as HTMLInputElement).value)}
							aria-label={`Name the suggested Space ${sg.label}`}
						/>
						<button
							class="btn sm pri"
							type="button"
							onclick={() => acceptSuggestion(sg)}
							disabled={busy || !(suggestionNames[sg.id] ?? '').trim()}>Keep it</button
						>
						<button class="btn sm ghost" type="button" onclick={() => dismissSuggestion(sg)} disabled={busy}>
							Dismiss
						</button>
					</div>
				</div>
			{/each}
		</section>
	{/if}

	<section class="sec">
		<div class="eyebrow">Your Spaces</div>
		{#if spaces.length === 0}
			<p class="hint">No Spaces yet.</p>
		{/if}
		{#each spaces as space (space.id)}
			<div class="sset">
				{#if editing === space.id}
					<label class="field">
						<span>Name</span>
						<input class="input" bind:value={editName} />
					</label>
					<div class="editrow">
						<label class="field">
							<span>Group</span>
							<select class="input" bind:value={editGroupId} aria-label="Group">
								<option value="">Ungrouped</option>
								{#each groups as group (group.id)}
									<option value={group.id}>{group.name}</option>
								{/each}
							</select>
						</label>
						<div class="field">
							<span>Icon</span>
							<div class="icon-pick" role="group" aria-label="Icon">
								{#each SPACE_ICONS as icon (icon)}
									<button
										type="button"
										class="icon-opt"
										aria-pressed={editIcon === icon}
										aria-label={icon}
										title={icon}
										onclick={() => (editIcon = icon)}
									>
										<Icon name={icon} size={17} />
									</button>
								{/each}
							</div>
						</div>
					</div>
					{#if space.kind !== 'manual'}
						<label class="field">
							<span>Rule (JSON)</span>
							<textarea class="ta" rows="5" bind:value={editRule} spellcheck="false"></textarea>
						</label>
						<p class="hint">
							{#if editPreview !== null}· <strong>{editPreview}</strong> match now{/if}
						</p>
					{/if}
					<div class="row">
						{#if space.kind !== 'manual'}
							<button class="btn" type="button" onclick={previewEdit}>Preview</button>
						{/if}
						<button class="btn pri" type="button" onclick={() => saveEdit(space)} disabled={busy}>Save</button>
						<button class="btn ghost" type="button" onclick={() => (editing = null)}>Cancel</button>
					</div>
				{:else}
					<div class="row wrap">
						<div class="grow">
							<strong>{space.name}</strong>
							<span class="dim"> · {space.kind} · {space.count} item{space.count === 1 ? '' : 's'}</span>
							{#if space.slug}<span class="dim"> · system</span>{/if}
						</div>
						{#if !space.slug}
							<button class="btn sm" type="button" onclick={() => startEdit(space)}>Edit</button>
							<button class="btn sm ghost" type="button" onclick={() => remove(space)} disabled={busy}>Delete</button>
						{/if}
					</div>
				{/if}
			</div>
		{/each}
	</section>
</div>
