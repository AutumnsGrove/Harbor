// Shared state for the floating bottom band (the search pill, the save plus and
// the assistant slot). Home and the Spaces screen both mount LibraryBand; the
// page needs to know when the composer is open so keyboard shortcuts behind it
// stay quiet.
export const band = $state({ composing: false });
