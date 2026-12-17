<script lang="ts">
	// The one grouped Spaces list (plans/14-quiet-chrome.md): the phone's Spaces
	// screen and the desktop drawer both render this. Edit mode belongs to the
	// screen; the drawer is navigation only.
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';

	import { api, isApiError, type Space, type SpaceGroup } from '#lib/api';
	import { shelf } from '#lib/shelf.svelte';

	import Icon from './Icon.svelte';

	let { edit = false }: { edit?: boolean } = $props();

	let spaces = $state<Space[]>([]);
	let groups = $state<SpaceGroup[]>([]);
	let total = $state<number | null>(null);
	let loading = $state(true);
	let problem = $state<string | null>(null);
	let busy = $state(false);
	let collapsed = $state<Set<string>>(new Set());

	const ungrouped = $derived(spaces.filter((space) => !groups.some((g) => g.id === space.groupId)));
	const spaceIcon = (space: Space) => space.icon || 'folder';

	function message(error: unknown): string {
		if (isApiError(error)) return error.message;
		return error instanceof Error ? error.message : 'Something went wrong.';
	}

	async function reload() {
		try {
			const [list, status] = await Promise.all([
				api.spaces.list(),
				api.status().catch(() => null)
			]);
			spaces = list.spaces;
			groups = list.groups;
			if (status) total = status.items_total;
			problem = null;
		} catch (error) {
			problem = message(error);
		} finally {
			loading = false;
		}
	}

	onMount(() => {
		void reload();
	});

	async function pick(id: string) {
		shelf.space = id;
		shelf.sidebarOpen = false;
		if (page.url.pathname !== '/') await goto('/');
	}

	function toggleGroup(id: string) {
		const next = new Set(collapsed);
		if (next.has(id)) next.delete(id);
		else next.add(id);
		collapsed = next;
	}

	async function action(work: () => Promise<void>) {
		if (busy) return;
		busy = true;
		problem = null;
		try {
			await work();
			await reload();
		} catch (error) {
			problem = message(error);
		} finally {
			busy = false;
		}
	}

	function renameGroup(group: SpaceGroup, value: string, input: HTMLInputElement) {
		const name = value.trim();
		if (!name || name === group.name) {
			input.value = group.name;
			return;
		}
		void action(async () => {
			const answer = await api.spaceGroups.update(group.id, { name });
			groups = groups.map((g) => (g.id === group.id ? answer.group : g));
		});
	}

	function moveGroup(group: SpaceGroup, delta: number) {
		const index = groups.findIndex((g) => g.id === group.id);
		const position = Math.max(0, Math.min(groups.length - 1, index + delta));
		if (position === index) return;
		void action(async () => {
			await api.spaceGroups.update(group.id, { position });
		});
	}

	function deleteGroup(group: SpaceGroup) {
		const members = spaces.filter((space) => space.groupId === group.id).length;
		const destination = groups.find((g) => g.id !== group.id);
		const note = destination
			? `Its ${members} Space${members === 1 ? '' : 's'} move to “${destination.name}”. No Space or item is deleted.`
			: `It is the only group, so its ${members} Space${members === 1 ? '' : 's'} become Ungrouped. No Space or item is deleted.`;
		if (!confirm(`Delete the “${group.name}” group? ${note}`)) return;
		void action(async () => {
			await api.spaceGroups.remove(group.id);
		});
	}

	function newGroup() {
		void action(async () => {
			await api.spaceGroups.create('New group');
		});
	}

	function moveSpace(space: Space, groupId: string) {
		void action(async () => {
			await api.spaces.update(space.id, { groupId: groupId || null });
		});
	}

	function editSpace(spaceId: string) {
		shelf.sidebarOpen = false;
		void goto(`/settings/spaces?edit=${encodeURIComponent(spaceId)}`);
	}

	function newSpace(groupId: string | null) {
		shelf.sidebarOpen = false;
		void goto(groupId ? `/settings/spaces?group=${encodeURIComponent(groupId)}` : '/settings/spaces');
	}
</script>

{#snippet spaceRow(space: Space)}
	<div class="srow" aria-current={shelf.space === space.id ? 'true' : undefined}>
		<button
			class="srow-main"
			type="button"
			aria-current={shelf.space === space.id ? 'true' : undefined}
			onclick={() => (edit ? editSpace(space.id) : pick(space.id))}
		>
			<span class="srow-ic"><Icon name={spaceIcon(space)} size={16} /></span>
			<span class="srow-name">{space.name}</span>
			<span class="srow-count num">{space.count.toLocaleString()}</span>
		</button>
		{#if edit}
			<select
				class="srow-move"
				aria-label={`Move ${space.name} to a group`}
				value={space.groupId ?? ''}
				disabled={busy}
				onchange={(event) => moveSpace(space, event.currentTarget.value)}
			>
				{#each groups as group (group.id)}
					<option value={group.id}>{group.name}</option>
				{/each}
				<option value="">Ungrouped</option>
			</select>
		{/if}
	</div>
{/snippet}

{#if loading}
	<p class="hint shelf-hint" role="status">Reading Spaces…</p>
{:else}
	{#if problem}<p class="hint shelf-problem" role="alert">{problem}</p>{/if}
	<div class="shelf">
		<div class="panel shelf-group">
			<div class="srow" aria-current={shelf.space === '' ? 'true' : undefined}>
				<button
					class="srow-main"
					type="button"
					aria-current={shelf.space === '' ? 'true' : undefined}
					onclick={() => pick('')}
				>
					<span class="srow-ic"><Icon name="layers" size={16} /></span>
					<span class="srow-name">Everything</span>
					{#if total !== null}<span class="srow-count num">{total.toLocaleString()}</span>{/if}
				</button>
			</div>
		</div>

		{#each groups as group, gi (group.id)}
			{@const members = spaces.filter((space) => space.groupId === group.id)}
			{@const open = edit || !collapsed.has(group.id)}
			<section class="shelf-sec">
				<div class="shelf-head">
					{#if edit}
						<input
							class="in shelf-gname"
							value={group.name}
							aria-label="Group name"
							maxlength="60"
							disabled={busy}
							onchange={(event) => renameGroup(group, event.currentTarget.value, event.currentTarget)}
						/>
					{:else}
						<button
							class="shelf-gtoggle"
							type="button"
							aria-expanded={open}
							onclick={() => toggleGroup(group.id)}
						>
							<Icon name={open ? 'chevron-down' : 'chevron-right'} size={14} />
							{group.name}
						</button>
					{/if}
					<span class="sp"></span>
					{#if edit}
						<button
							class="ibtn plain sm"
							type="button"
							aria-label={`Move ${group.name} up`}
							title="Move up"
							disabled={busy || gi === 0}
							onclick={() => moveGroup(group, -1)}><Icon name="arrow-up" size={15} /></button
						>
						<button
							class="ibtn plain sm"
							type="button"
							aria-label={`Move ${group.name} down`}
							title="Move down"
							disabled={busy || gi === groups.length - 1}
							onclick={() => moveGroup(group, 1)}><Icon name="arrow-down" size={15} /></button
						>
						<button
							class="ibtn plain sm"
							type="button"
							aria-label={`Delete the ${group.name} group`}
							title="Delete group"
							disabled={busy}
							onclick={() => deleteGroup(group)}><Icon name="trash" size={15} /></button
						>
					{/if}
					<button
						class="ibtn plain sm"
						type="button"
						aria-label={`New Space in ${group.name}`}
						title={`New Space in ${group.name}`}
						onclick={() => newSpace(group.id)}><Icon name="plus" size={15} /></button
					>
				</div>
				{#if open}
					<div class="panel shelf-group">
						{#each members as space (space.id)}
							{@render spaceRow(space)}
						{:else}
							<p class="hint shelf-empty">No Spaces here yet.</p>
						{/each}
					</div>
				{/if}
			</section>
		{/each}

		{#if ungrouped.length > 0}
			<section class="shelf-sec">
				<div class="shelf-head">
					<span class="shelf-gtoggle static"><Icon name="folder" size={14} /> Ungrouped</span>
				</div>
				<div class="panel shelf-group">
					{#each ungrouped as space (space.id)}
						{@render spaceRow(space)}
					{/each}
				</div>
			</section>
		{/if}

		{#if edit}
			<button class="btn sm ghost shelf-newgroup" type="button" disabled={busy} onclick={newGroup}>
				<Icon name="plus" size={15} /> New group
			</button>
		{/if}
	</div>
{/if}
