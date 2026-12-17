// The shelf's shared state (plans/14-quiet-chrome.md): which Space Home shows
// and whether the desktop drawer is open. The drawer starts closed on every
// load and is never remembered, and picking a Space closes it.
export const shelf = $state({
	space: '' as string,
	sidebarOpen: false
});

export function closeDrawer(): void {
	shelf.sidebarOpen = false;
}
