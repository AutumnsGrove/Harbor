<script lang="ts">
	import { onMount } from 'svelte';

	import {
		api,
		isApiError,
		type AvailableResponse,
		type Item,
		type UpdateStatusResponse,
		type UsageResponse,
		type VersionResponse
	} from '#lib/api';
	import {
		COLUMN_OPTIONS,
		COLUMNS_EVENT,
		MAX_MOBILE_COLUMNS,
		isPhoneWidth,
		readColumns,
		saveColumnChoice,
		type ColumnKind,
		type ColumnPrefs
	} from '#lib/columns';
	import { attention, refreshAttention } from '#lib/attention.svelte';
	import { dailySeries } from '#lib/sparkline';

	import Icon from '../../lib/components/Icon.svelte';

	type UpdateState = 'idle' | 'checking' | 'available' | 'requesting' | 'requested' | 'uptodate';

	let version = $state<VersionResponse | null>(null);
	let available = $state<AvailableResponse | null>(null);
	let lastUpdate = $state<UpdateStatusResponse | null>(null);
	let updateState = $state<UpdateState>('idle');
	let problem = $state<string | null>(null);
	let deleted = $state<Item[]>([]);
	let deletedProblem = $state<string | null>(null);
	let purging = $state<string | null>(null);
	let restoring = $state<string | null>(null);
	let usage = $state<UsageResponse | null>(null);
	let usageProblem = $state<string | null>(null);
	let columnPrefs = $state<ColumnPrefs>(readColumns());
	let onPhone = $state(typeof window !== 'undefined' && isPhoneWidth(window.innerWidth));

	// One toggle, editing the choice for the device class in use: a phone writes
	// the mobile value and a tablet/desktop writes the wide one, so the two stay
	// independent. Options that cannot fit on a phone are shown disabled.
	const columnKind = $derived<ColumnKind>(onPhone ? 'mobile' : 'wide');
	const columnCount = $derived(columnPrefs[columnKind]);

	function chooseColumns(count: number) {
		if (columnKind === 'mobile' && count > MAX_MOBILE_COLUMNS) return;
		columnPrefs = saveColumnChoice(columnKind, count);
	}

	// Settings → AI usage (issue #52). The budget comes from the server so the
	// bar has a denominator that is not hardcoded here.
	const monthPct = $derived(
		usage && usage.budgetUsd > 0 ? Math.min(100, (usage.monthToDateUsd / usage.budgetUsd) * 100) : 0
	);
	const overBudget = $derived(monthPct >= 70);
	// Filled from the server's sparse days, so the sparkline is time rather than
	// the sequence of days that happened to have calls (issue #52).
	const series = $derived(usage ? dailySeries(usage.byDay, usage.days) : []);
	const peakDay = $derived(Math.max(0, ...series.map((day) => day.usd)));
	const backlogEstimate = $derived(usage ? usage.backlogItems * usage.avgCostPerItem : 0);

	function money(value: number): string {
		if (!Number.isFinite(value)) return '$0.00';
		// A call costs a fraction of a cent, so two decimals would read as zero.
		if (value > 0 && value < 0.01) return `$${value.toFixed(4)}`;
		return `$${value.toFixed(2)}`;
	}

	function calls(count: number): string {
		return `${count} call${count === 1 ? '' : 's'}`;
	}

	async function loadUsage() {
		try {
			usage = await api.usage.get(30);
			usageProblem = null;
		} catch (error) {
			usageProblem = message(error);
		}
	}

	function message(error: unknown): string {
		if (isApiError(error)) {
			if (error.status === 403) {
				return 'Not signed in through Tailscale. Open Harbor from its tailnet address.';
			}
			return error.message;
		}
		return error instanceof Error ? error.message : 'Something went wrong.';
	}

	async function loadDeleted() {
		try {
			const answer = await api.items.list({ deleted: true, limit: 50 });
			deleted = answer.items;
			deletedProblem = null;
		} catch (error) {
			deletedProblem = message(error);
		}
	}

	function daysLeft(iso: string | undefined): number {
		if (!iso) return 30;
		const days = Math.floor((Date.now() - new Date(iso).getTime()) / 86_400_000);
		return Math.min(30, Math.max(0, 30 - days));
	}

	async function purgeNow(entry: Item) {
		if (!confirm('Delete this item permanently? Its media and archive keys go with it and cannot be restored.'))
			return;
		purging = entry.id;
		try {
			await api.bulk({ action: 'purge', ids: [entry.id] });
			await loadDeleted();
		} catch (error) {
			deletedProblem = message(error);
		} finally {
			purging = null;
		}
	}

	async function restore(entry: Item) {
		restoring = entry.id;
		try {
			await api.items.restore(entry.id);
			await loadDeleted();
		} catch (error) {
			deletedProblem = message(error);
		} finally {
			restoring = null;
		}
	}

	function deletedWhen(iso: string | undefined): string {
		if (!iso) return 'recently';
		return new Date(iso).toLocaleString(undefined, {
			month: 'short',
			day: 'numeric',
			hour: '2-digit',
			minute: '2-digit'
		});
	}

	async function load() {
		void loadDeleted();
		try {
			version = await api.version();
			lastUpdate = await api.update.status().catch(() => null);
			const answer = await api.update.available();
			available = answer;
			if (answer.available) updateState = 'available';
		} catch (error) {
			problem = message(error);
		}
	}

	async function checkForUpdates() {
		updateState = 'checking';
		problem = null;
		// "No update" and "the watcher never ran" both look like
		// `{"available":false}`, so completion has to come from status.json. A
		// finished run writes a new `at`; comparing it with the value seen before
		// asking is clock-independent — the phone and the potato never have to
		// agree on the time.
		const baseline = lastUpdate?.at ?? '';
		try {
			await api.update.check();
			const deadline = Date.now() + 15_000;
			while (Date.now() < deadline) {
				await new Promise((resolve) => setTimeout(resolve, 1_000));
				const answer = await api.update.available();
				available = answer;
				const status = await api.update.status().catch(() => null);
				if (status) lastUpdate = status;
				if (answer.available) {
					updateState = 'available';
					return;
				}
				if (status && status.status !== 'busy' && status.at && status.at !== baseline) {
					updateState = 'uptodate';
					return;
				}
			}
			updateState = 'idle';
			problem =
				'No answer from the watcher in 15 seconds. It may not be installed on this host yet (deploy/install.sh).';
		} catch (error) {
			updateState = 'idle';
			problem = message(error);
		}
	}

	// The page says it reloads when the new version answers, so it does. The
	// container is recreated underneath this page, so failed requests are the
	// expected state for a while, not an error to report.
	async function waitForNewVersion(before: string) {
		const deadline = Date.now() + 150_000;
		while (Date.now() < deadline) {
			await new Promise((resolve) => setTimeout(resolve, 2_000));
			try {
				const current = await api.version();
				if (current.version !== before) {
					location.reload();
					return;
				}
			} catch {
				// Being recreated: try again.
			}
		}
	}

	async function applyUpdate() {
		updateState = 'requesting';
		problem = null;
		try {
			await api.update.start();
			updateState = 'requested';
			void waitForNewVersion(version?.version ?? '');
		} catch (error) {
			updateState = 'available';
			problem = message(error);
		}
	}

	onMount(() => {
		void load();
		void loadUsage();
		void refreshAttention();

		// The feed picks --cols-mobile with @container app (max-width: 720px), which
		// measures .app's content box rather than the viewport. Observe that same
		// box so a scrollbar cannot make Settings edit one class while home renders
		// the other.
		const shell = document.querySelector<HTMLElement>('.app');
		const syncViewport = () =>
			(onPhone = isPhoneWidth(shell ? shell.clientWidth : window.innerWidth));
		const syncColumns = () => (columnPrefs = readColumns());
		syncViewport();
		let observer: ResizeObserver | undefined;
		if (shell && typeof ResizeObserver !== 'undefined') {
			observer = new ResizeObserver(syncViewport);
			observer.observe(shell);
		}
		window.addEventListener('resize', syncViewport);
		window.addEventListener(COLUMNS_EVENT, syncColumns);
		return () => {
			observer?.disconnect();
			window.removeEventListener('resize', syncViewport);
			window.removeEventListener(COLUMNS_EVENT, syncColumns);
		};
	});
</script>

<svelte:head>
	<title>Settings — Harbor</title>
</svelte:head>

<header class="pagehead tight">
	<h1 class="h1 compact">Settings</h1>
</header>

<div class="settings">
	<nav class="snav" aria-label="Settings sections">
		<a href="#deployment">Deployment</a>
		<a href="#columns">Columns</a>
		<a href="#sources">Sources</a>
		<a href="#import">Import</a>
		<a href="/settings/tags">Tags</a>
		<a href="/settings/spaces">Spaces</a>
		<a href="/needs-attention">Needs attention</a>
		<a href="#ai-usage">AI usage</a>
		<a href="#recently-deleted">Recently deleted</a>
		<a href="/settings/status">Status</a>
	</nav>

	<div class="sbody">
		<section class="sset" id="deployment">
			<div class="row wrap">
				<div class="grow">
					<h2 class="h2">Deployment</h2>
					<p class="note">
						{version
							? version.deployment + ' deployment, image pinned by digest'
							: 'Reading the running binary'}
					</p>
				</div>

				<!-- The lamp is lit only once the binary has answered: this page loading
				     is the proof it is up, and the dot says so without a status word. -->
				<span class="plate" title="The running version">
					{#if version}<i class="lamp" aria-hidden="true"></i>{/if}{version?.version ?? '…'}
				</span>

				{#if updateState === 'idle'}
					<button class="btn" onclick={checkForUpdates}>Check for updates</button>
				{:else if updateState === 'checking'}
					<span class="pill">Checking…</span>
				{:else if updateState === 'available'}
					<span class="pill acc">update available</span>
					<button class="btn pri" onclick={applyUpdate}>Update now</button>
				{:else if updateState === 'requesting'}
					<span class="pill">Requesting…</span>
				{:else if updateState === 'requested'}
					<span class="pill ok">requested</span>
				{:else if updateState === 'uptodate'}
					<span class="pill ok">up to date</span>
				{/if}
			</div>

			{#if updateState === 'requested'}
				<div class="callout">
					<span>
						The watcher takes a snapshot of the database first, then pulls the new image and
						recreates the container. If the new version is not healthy it restores the snapshot and
						the previous version. This page reloads when the new one answers.
					</span>
				</div>
			{/if}

			{#if available?.available}
				<div class="callout ok">
					<span>
						A newer image is available{available.version ? ` (${available.version})` : ''}. Applying it
						takes about a minute.
					</span>
				</div>
			{/if}

			{#if problem}
				<div class="callout amb" role="status">
					<span>{problem}</span>
				</div>
			{/if}

			<dl class="prov">
				<dt>Last update</dt>
				<dd class="wrap">
					{#if lastUpdate && lastUpdate.status !== 'unknown'}
						<span class="code">{lastUpdate.status}</span>{#if lastUpdate.version}
							· {lastUpdate.version}{/if}{#if lastUpdate.at} · {lastUpdate.at}{/if}
					{:else}
						The watcher has not recorded a run yet.
					{/if}
				</dd>
			</dl>
		</section>

		<section class="sset" id="columns">
			<div class="row wrap">
				<div class="grow">
					<h2 class="h2">Columns</h2>
					<p class="note">
						{#if onPhone}
							How many cards sit side by side on this phone. A phone fits up to two; the
							other counts are for tablets and desktops.
						{:else}
							How many cards sit side by side on tablets and desktops. Phones keep their
							own count.
						{/if}
					</p>
				</div>
				<span class="pill">{columnCount} {columnCount === 1 ? 'column' : 'columns'}</span>
			</div>

			<div class="seg" role="radiogroup" aria-label="Columns">
				{#each COLUMN_OPTIONS as count (count)}
					<button
						type="button"
						role="radio"
						aria-checked={columnCount === count}
						class:on={columnCount === count}
						disabled={columnKind === 'mobile' && count > MAX_MOBILE_COLUMNS}
						title={columnKind === 'mobile' && count > MAX_MOBILE_COLUMNS
							? 'Too many for a phone'
							: undefined}
						onclick={() => chooseColumns(count)}
					>
						{count}
					</button>
				{/each}
			</div>
		</section>

		<section class="sset" id="sources">
			<div class="row wrap">
				<div class="grow">
					<h2 class="h2">Sources and tokens</h2>
					<p class="note">
						Telegram and the iOS Shortcut each have their own token. Rotate or revoke one without touching
						the other.
					</p>
				</div>
				<a class="btn" href="/settings/doors">Open <Icon name="arrow-right" size={15} /></a>
			</div>
		</section>

		<section class="sset" id="import">
			<div class="row wrap">
				<div class="grow">
					<h2 class="h2">Import</h2>
					<p class="note">
						Move your Raindrop library, or a browser's bookmarks, into Harbor. Merged by canonical link,
						so importing the same file twice is safe.
					</p>
				</div>
				<a class="btn" href="/settings/import">Open <Icon name="arrow-right" size={15} /></a>
			</div>
		</section>

		<section class="sset" id="tags-spaces">
			<div class="row wrap">
				<div class="grow">
					<h2 class="h2">Tags and Spaces</h2>
					<p class="note">Rename, merge or delete canonical tags; build rule-driven Spaces and the manual collections.</p>
				</div>
				<a class="btn" href="/settings/tags">Tags <Icon name="arrow-right" size={15} /></a>
				<a class="btn" href="/settings/spaces">Spaces <Icon name="arrow-right" size={15} /></a>
			</div>
		</section>

		<section class="sset" id="needs-attention">
			<div class="row wrap">
				<div class="grow">
					<h2 class="h2">Needs attention</h2>
					<p class="note">
						Saves Harbor could not read the page for — the link, your note and any images are always
						kept. Retry them, or dismiss the ones you do not care about.
					</p>
				</div>
				{#if attention.total > 0}
					<span class="pill amb">{attention.total} waiting</span>
				{/if}
				<a class="btn" href="/needs-attention">Open <Icon name="arrow-right" size={15} /></a>
			</div>
		</section>

		<section class="sset" id="ai-usage">
			<div class="row wrap">
				<div class="grow">
					<h2 class="h2">AI usage</h2>
					<p class="note">What the model calls cost.</p>
				</div>
				{#if usage && usage.calls > 0}
					<span class="pill">{calls(usage.calls)} recorded</span>
				{/if}
			</div>

			{#if usageProblem}
				<p class="callout amb" role="status">{usageProblem}</p>
			{:else if !usage}
				<p class="note">Reading the usage table…</p>
			{:else if usage.calls === 0}
				<div class="quiet">
					<span class="beacon sm idle" aria-hidden="true"></span>
					<div>
						<strong>No calls recorded yet</strong>
						<p>
							The first save that reaches a model appears here. An empty table is not the same claim as
							spending nothing.
						</p>
					</div>
				</div>
			{:else}
				<div class="usage-month">
					<div class="row">
						<span class="grow">{money(usage.monthToDateUsd)} this month</span>
						<span class="dim num" class:amb={overBudget}
							>{usage.budgetUsd > 0 ? `of ${money(usage.budgetUsd)}` : 'no budget set'}</span
						>
					</div>
					{#if usage.budgetUsd > 0}
						<svg
							class="usage-bar"
							viewBox="0 0 100 6"
							preserveAspectRatio="none"
							role="img"
							aria-label={`${monthPct.toFixed(0)} percent of the monthly budget`}
						>
							<rect class="track" width="100" height="6" />
							<rect class="fill" class:warn={overBudget} width={monthPct} height="6" />
						</svg>
					{/if}
					<p class="note">
						{money(usage.totalUsd)} all time over {usage.itemsWithUsage}
						{usage.itemsWithUsage === 1 ? 'item' : 'items'}
						{#if usage.itemsWithUsage > 0}· about {money(usage.avgCostPerItem)} a save{/if}
					</p>
				</div>

				{#if usage.backlogItems > 0}
					<p class="note">
						{usage.backlogItems} still queued ≈ {money(backlogEstimate)} at the recorded average. The
						provider bills as the queue drains, not before.
					</p>
				{/if}

				<svg
					class="spark"
					viewBox={`0 0 ${Math.max(series.length * 4, 4)} 24`}
					preserveAspectRatio="none"
					role="img"
					aria-label="Spend per day for the last month"
				>
					{#each series as day, index (day.day)}
						<rect
							x={index * 4 + 0.5}
							y={peakDay > 0 ? 23 - Math.max(1, (day.usd / peakDay) * 21) : 22}
							width="3"
							height={peakDay > 0 ? Math.max(1, (day.usd / peakDay) * 21) : 1}
						/>
					{/each}
				</svg>

				<div class="rows">
					{#each usage.bySurface as group (group.key)}
						<div>
							<div class="grow">
								<div class="t">{group.key}</div>
								<div class="s">{calls(group.calls)}</div>
							</div>
							<span class="num dim">{money(group.usd)}</span>
						</div>
					{/each}
				</div>
			{/if}

			<p class="note">
				This covers model calls only; Cloudflare's bill is separate.
			</p>
		</section>

		<section class="sset" id="recently-deleted">
			<h2 class="h2">Recently deleted</h2>
			{#if deletedProblem}
				<p class="callout amb" role="status">{deletedProblem}</p>
			{:else if deleted.length === 0}
				<div class="quiet">
					<span class="beacon sm idle" aria-hidden="true"></span>
					<div>
						<strong>Nothing in the bin</strong>
						<p>Deleted items stay here for 30 days, then they are purged.</p>
					</div>
				</div>
			{:else}
				<div class="rows">
					{#each deleted as entry (entry.id)}
						<div>
							<div class="grow">
								<div class="t">{entry.title || entry.url || 'Untitled note'}</div>
								<div class="s">
									deleted {deletedWhen(entry.deletedAt)} · {daysLeft(entry.deletedAt)} days left · {entry.kind}
								</div>
							</div>
							<button class="btn sm" onclick={() => restore(entry)} disabled={restoring === entry.id || purging === entry.id}>
								{restoring === entry.id ? 'Restoring…' : 'Restore'}
							</button>
							<button class="btn sm ghost" onclick={() => purgeNow(entry)} disabled={purging === entry.id || restoring === entry.id}>
								{purging === entry.id ? 'Deleting…' : 'Delete now'}
							</button>
						</div>
					{/each}
				</div>
			{/if}
		</section>
	</div>
</div>
