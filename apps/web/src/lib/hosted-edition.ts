/**
 * Whether this is the hosted service. The server renders the edition tag only
 * there; a self-hosted instance has none.
 */
export function isHostedEdition(): boolean {
	return (
		typeof document !== 'undefined' &&
		document.querySelector('meta[name="openpost-edition"]')?.getAttribute('content') === 'cloud'
	);
}

/**
 * Google shows "Google hasn't verified this app" before its consent page until
 * its review of PostCC passes. Set this to false on that day: the note beside
 * Connect YouTube goes away everywhere.
 */
const GOOGLE_REVIEW_PENDING = true;

/** Whether to prepare people for Google's warning page. Never on a self-hosted instance. */
export function googleReviewPending(): boolean {
	return GOOGLE_REVIEW_PENDING && isHostedEdition();
}
