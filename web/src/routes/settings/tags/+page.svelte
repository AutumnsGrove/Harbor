<script lang="ts">
	// Settings → Tags: rename, merge (into a picker) and delete. Counts are live
	// items only; a merge leaves the old spelling as an alias on the server.
	import { onMount } from 'svelte';

	import { api, type Tag } from '#lib/api';
	import Icon from '../../../lib/components/Icon.svelte';

	let tags = $state<Tag[]>([]);
	let problem = $state<string | null>(null);
	let notice = $state<string | null>(null);
	let busy = $state(false);
	let renames = $state<Record<number, string>>({});
	let merges = $state<Record<number, string>>({});

	function fail(error: unknown) {
		problem = error instanceof Error ? error.message : 'Something went wrong.';
	}
	async function reload() {
		try {
			tags = (await api.tags.list()).tags;
		} catch (error) {
			fail(error);
		}
	}

	async function rename(tag: Tag) {
		const name = (renames[tag.id] ?? '').trim();
		if (!name) return;
		busy = true;
		problem = null;
		notice = null;
		try {
			await api.tags.rename(tag.id, name);
			delete renames[tag.id];
			notice = `Renamed to “${name}”.`;
			await reload();
		} catch (error) {
			fail(error);
		} finally {
			busy = false;
		}
	}

	async function merge(tag: Tag) {
		const into = Number(merges[tag.id] ?? 0);
		if (!into || into === tag.id) return;
		const target = tags.find((t) => t.id === into);
		busy = true;
		problem = null;
		notice = null;
		try {
			await api.tags.merge(tag.id, into);
			delete merges[tag.id];
			notice = `Merged “${tag.name}” into “${target?.name ?? into}”. Its old spelling is an alias now.`;
			await reload();
		} catch (error) {
			fail(error);
		} finally {
			busy = false;
		}
	}

	async function remove(tag: Tag) {
		if (!confirm(`Delete the tag “${tag.name}”? ${tag.count} item${tag.count === 1 ? '' : 's'} lose it; the items stay.`)) return;
		busy = true;
		problem = null;
		notice = null;
		try {
			await api.tags.remove(tag.id);
			notice = `Deleted “${tag.name}”.`;
			await reload();
		} catch (error) {
			fail(error);
		} finally {
			busy = false;
		}
	}

	onMount(reload);
</script>

<svelte:head>
	<title>Tags — Harbor</title>
</svelte:head>

<div class="page narrow">
	<p class="breadcrumb"><a href="/settings"><Icon name="arrow-left" size={15} /> Settings</a></p>
	<header class="pagehead">
		<h1 class="h1">Tags</h1>
		<p class="lead">Rename or merge canonical tags. A merge keeps the old spelling as an alias, so a re-import or a later AI tag resolves to the new one.</p>
	</header>

	{#if problem}<p class="callout amb" role="alert">{problem}</p>{/if}
	{#if notice}<p class="callout ok" role="status">{notice}</p>{/if}

	{#if tags.length === 0}
		<p class="hint">No tags yet.</p>
	{/if}

	{#each tags as tag (tag.id)}
		<div class="sset">
			<div class="row wrap">
				<div class="grow">
					<strong>{tag.name}</strong> <span class="dim">· {tag.count} item{tag.count === 1 ? '' : 's'}</span>
				</div>
				<input
					class="input sm"
					placeholder="Rename to…"
					value={renames[tag.id] ?? ''}
					oninput={(e) => (renames[tag.id] = (e.currentTarget as HTMLInputElement).value)}
					aria-label={`Rename ${tag.name}`}
				/>
				<button class="btn sm" type="button" onclick={() => rename(tag)} disabled={busy}>Rename</button>
				<select
					class="input sm"
					value={merges[tag.id] ?? ''}
					onchange={(e) => (merges[tag.id] = (e.currentTarget as HTMLSelectElement).value)}
					aria-label={`Merge ${tag.name} into`}
				>
					<option value="">Merge into…</option>
					{#each tags as target (target.id)}
						{#if target.id !== tag.id}
							<option value={String(target.id)}>{target.name}</option>
						{/if}
					{/each}
				</select>
				<button class="btn sm" type="button" onclick={() => merge(tag)} disabled={busy || !merges[tag.id]}>Merge</button>
				<button class="btn sm ghost" type="button" onclick={() => remove(tag)} disabled={busy}>Delete</button>
			</div>
		</div>
	{/each}
</div>
