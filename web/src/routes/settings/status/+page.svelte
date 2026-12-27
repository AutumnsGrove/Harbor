<script lang="ts">
	// Settings → Status (plans/11, plans/12b): the operator's page. Answers
	// whether the Worker poll loop is working, whether anything is stuck, when
	// the last backup and link check ran, how much disk is left, and what the
	// search vector cache holds. Counts and timestamps only — no titles or URLs.
	import { onMount } from 'svelte';

	import { api, isApiError, type StatusResponse } from '#lib/api';

	import Icon from '../../../lib/components/Icon.svelte';

	let status = $state<StatusResponse | null>(null);
	let problem = $state<string | null>(null);
	let loaded = $state(false);

	function message(error: unknown): string {
		if (isApiError(error)) {
			if (error.status === 403) {
				return 'Not signed in through Tailscale. Open Harbor from its tailnet address.';
			}
			return error.message;
		}
		return error instanceof Error ? error.message : 'Something went wrong.';
	}

	async function load() {
		try {
			status = await api.status();
			problem = null;
		} catch (error) {
			problem = message(error);
		} finally {
			loaded = true;
		}
	}

	onMount(() => {
		void load();
		const timer = setInterval(() => void load(), 15_000);
		return () => clearInterval(timer);
	});

	function when(iso: string | null | undefined): string {
		if (!iso) return 'never';
		const date = new Date(iso);
		if (Number.isNaN(date.getTime())) return 'unknown';
		return date.toLocaleString(undefined, {
			month: 'short',
			day: 'numeric',
			hour: '2-digit',
			minute: '2-digit'
		});
	}

	function bytes(value: number | undefined): string {
		if (!value) return '';
		if (value >= 1024 * 1024 * 1024) return `${(value / (1024 * 1024 * 1024)).toFixed(1)} GB`;
		if (value >= 1024 * 1024) return `${(value / (1024 * 1024)).toFixed(1)} MB`;
		if (value >= 1024) return `${Math.round(value / 1024)} KB`;
		return `${value} B`;
	}

	function minutes(iso: string | null): number | null {
		if (!iso) return null;
		const then = new Date(iso).getTime();
		if (Number.isNaN(then)) return null;
		return Math.max(0, (Date.now() - then) / 60_000);
	}

	// Polling is healthy when the Worker is configured, there is no recorded
	// error, and the last success is recent (the loop's cadence is 30 s).
	const pollState = $derived.by(() => {
		if (!status) return '';
		if (!status.poll_configured) return 'none';
		if (status.poll_error) return 'error';
		const age = minutes(status.last_poll_ok);
		if (age === null || age > 5) return 'stale';
		return 'ok';
	});

	// A backup is stale once it is older than a day and a half: the nightly
	// 03:10 timer should have succeeded twice by then.
	const backupStale = $derived.by(() => {
		if (!status) return false;
		if (!status.last_backup) return true;
		const age = minutes(status.last_backup);
		return age === null || age > 36 * 60;
	});

	const cache = $derived(status?.vector_cache);
</script>

<svelte:head>
	<title>Status — Harbor</title>
</svelte:head>

<p class="breadcrumb">
	<a href="/settings"><Icon name="arrow-left" size={15} /> Settings</a>
</p>

<header class="pagehead tight">
	<h1 class="h1 compact">Status</h1>
	<p class="lead">
		Is it working? Counts, timestamps and the health of the background loops — no library content
		leaves this page.
	</p>
</header>

<div class="stack spaced">
	{#if problem}
		<div class="callout amb" role="status"><span>{problem}</span></div>
	{/if}
	{#if !loaded}
		<div class="callout"><span>Reading status…</span></div>
	{:else if status}
		{#if status.disk_used_pct !== undefined && status.disk_used_pct >= status.disk_warn_pct}
			<div class="callout amb" role="status">
				<span>
					Disk is {status.disk_used_pct.toFixed(1)}% full (warning at {status.disk_warn_pct}%). Export
					a copy, prune old archives, or delete media files — saves still work.
				</span>
			</div>
		{/if}
		<section class="panel" aria-label="Deployment">
			<div class="row wrap">
				<div class="grow">
					<h2 class="h3">Deployment</h2>
					<p class="note">The running binary and how long it has been up.</p>
				</div>
				<span class="pill ok"><i class="lamp" aria-hidden="true"></i>{status.version}</span>
			</div>
			<dl class="prov">
				<dt>Uptime</dt>
				<dd>{Math.floor(status.uptimeSeconds / 3600)}h {Math.floor((status.uptimeSeconds % 3600) / 60)}m</dd>
				<dt>Next maintenance</dt>
				<dd>{when(status.next_maintenance)}</dd>
			</dl>
		</section>

		<section class="panel" aria-label="Library and queues">
			<h2 class="h3">Library and queues</h2>
			<dl class="prov">
				<dt>Items</dt>
				<dd>{status.items_total.toLocaleString()} ({status.saved_this_week} saved this week)</dd>
				<dt>Enrichment queue</dt>
				<dd>{status.queue_depth} waiting</dd>
				<dt>Needs attention</dt>
				<dd>
					{#if status.needs_attention > 0}
						<a href="/needs-attention">{status.needs_attention} waiting</a>
					{:else}
						Nothing waiting
					{/if}
				</dd>
				<dt>Mirror</dt>
				<dd>
					{#if status.mirror_pending > 0}
						{status.mirror_pending} media file{status.mirror_pending === 1 ? '' : 's'} to copy to R2
					{:else}
						All media is mirrored
					{/if}
				</dd>
			</dl>
		</section>

		<section class="panel" aria-label="Poll loop">
			<div class="row wrap">
				<div class="grow">
					<h2 class="h3">Worker poll loop</h2>
					<p class="note">Pulls remote saves from the Worker onto the potato.</p>
				</div>
				{#if pollState === 'none'}
					<span class="pill">No Worker configured</span>
				{:else if pollState === 'ok'}
					<span class="pill ok"><Icon name="check" size={13} /> Polling</span>
				{:else if pollState === 'error'}
					<span class="pill amb"><Icon name="alert" size={13} /> Failing</span>
				{:else}
					<span class="pill amb"><Icon name="alert" size={13} /> Stale</span>
				{/if}
			</div>
			<dl class="prov">
				<dt>Last poll</dt>
				<dd>{when(status.last_poll)}</dd>
				<dt>Last good poll</dt>
				<dd>{when(status.last_poll_ok)}</dd>
				{#if status.next_poll}
					<dt>Next poll</dt>
					<dd>{when(status.next_poll)}</dd>
				{/if}
				{#if status.poll_error}
					<dt>Last error</dt>
					<dd class="wrap">{status.poll_error}</dd>
				{/if}
			</dl>
		</section>

		<section class="panel" aria-label="Backups and checks">
			<h2 class="h3">Backups and checks</h2>
			<dl class="prov">
				<dt>Last backup</dt>
				<dd>
					{#if status.last_backup}
						{when(status.last_backup)}{#if status.last_backup_bytes} · {bytes(status.last_backup_bytes)}{/if}
						{#if backupStale}<span class="pill amb">Stale</span>{/if}
					{:else}
						<span class="pill amb">No backup yet</span>
					{/if}
				</dd>
				<dt>Last link check</dt>
				<dd>{when(status.last_link_check)}</dd>
				<dt>Disk used</dt>
				<dd>
					{#if status.disk_used_pct !== undefined}
						{status.disk_used_pct.toFixed(1)}% ({Math.max(0, 100 - status.disk_used_pct).toFixed(1)}% left)
						{#if status.disk_used_pct >= status.disk_warn_pct}
							<span class="pill amb">Above {status.disk_warn_pct}% guardrail</span>
						{/if}
					{:else}
						unavailable
					{/if}
				</dd>
			</dl>
		</section>

		<section class="panel" aria-label="Search vectors">
			<h2 class="h3">Vector cache</h2>
			<dl class="prov">
				<dt>Vectors</dt>
				<dd>
					{#if cache && cache.vectors > 0}
						{cache.vectors.toLocaleString()} vectors · {cache.dims} dims · {cache.model}
					{:else}
						Not loaded
					{/if}
				</dd>
				<dt>Query embedding</dt>
				<dd>{cache?.embedder ? 'Available' : 'Not configured (keyword search only)'}</dd>
			</dl>
		</section>
	{/if}
</div>
