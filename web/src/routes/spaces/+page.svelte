<script lang="ts">
	// The Spaces list screen (plans/14-quiet-chrome.md): a second screen on the
	// phone (reached from the top-left button on Home; Harbor at its top-left leads back, Settings on its gear)
	// and the same grouped list as the desktop drawer. Edit mode belongs to this
	// screen; the drawer is navigation only.
	import Icon from '../../lib/components/Icon.svelte';
	import LibraryBand from '../../lib/components/LibraryBand.svelte';
	import SpaceList from '../../lib/components/SpaceList.svelte';
	import Wordmark from '../../lib/components/Wordmark.svelte';

	let editing = $state(false);
</script>

<svelte:head>
	<title>Spaces — Harbor</title>
</svelte:head>

<div class="spaces-screen">
	<div class="spaces-phonehead">
		<a class="brand" href="/" aria-label="Harbor, back to the library">
			<img class="brand-icon" src="/favicon.svg" alt="" width="28" height="28" />
			<Wordmark size={22} />
		</a>
		<span class="sp"></span>
		<a class="ibtn" href="/settings" aria-label="Settings" title="Settings">
			<Icon name="settings" size={18} />
		</a>
		{#if editing}
			<button class="btn sm pri" type="button" onclick={() => (editing = false)}>Done</button>
		{:else}
			<button
				class="ibtn"
				type="button"
				aria-label="Edit the Spaces list"
				title="Edit the Spaces list"
				onclick={() => (editing = true)}
			>
				<Icon name="pencil" size={17} />
			</button>
		{/if}
		<a class="ibtn acc" href="/settings/spaces" aria-label="New Space" title="New Space">
			<Icon name="plus" size={18} />
		</a>
	</div>
	<h1 class="ptitle spaces-title">Spaces</h1>

	<div class="spaces-headrow">
		<div>
			<a class="crumb-back" href="/"><Icon name="arrow-left" size={14} /> Library</a>
			<h1 class="h1">Spaces</h1>
			<p class="lead">
				Ways to browse by theme, never folders. Auto Spaces and saved searches update themselves;
				hand-picked ones are lists you curate. The group names are yours to change.
			</p>
		</div>
		<div class="row wrap">
			<button class="btn" class:pri={editing} type="button" onclick={() => (editing = !editing)}>
				<Icon name={editing ? 'check' : 'pencil'} size={15} />
				{editing ? 'Done' : 'Edit list'}
			</button>
			<a class="btn pri" href="/settings/spaces"><Icon name="plus" size={15} /> New Space</a>
		</div>
	</div>

	{#if editing}
		<p class="hint spaces-hint">
			Rename a group in place. The arrows reorder it, and deleting a group moves its Spaces to the
			first group — or leaves them Ungrouped when it was the last one. Change a Space's group from
			the picker on its row; edit its name, icon, group and rule under Settings → Spaces.
		</p>
	{/if}

	<SpaceList edit={editing} />
	<LibraryBand />
</div>
