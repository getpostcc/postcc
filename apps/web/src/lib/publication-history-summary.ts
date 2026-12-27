// What a line of a post's history says. The server names the steps for its own
// log ("Published to provider"); people read what happened to their post.
import { m } from '#lib/paraglide/messages.js';
import { serverText } from '#lib/server-text.svelte.ts';

const plainWords = new Map([
	['Publication created', m.publication_history_created],
	['Publication updated', m.publication_history_edited],
	['Media link prepared', m.publication_history_media_ready],
	['Provider delivery started', m.publication_history_sending],
	['Published to provider', m.publication_history_published],
	['Provider delivery failed', m.publication_history_send_failed],
	['Delivery retry started', m.publication_history_sending_again],
	['Waiting for the account to be reconnected', m.reconnect_wait_state],
	['Publish action confirmed', m.publication_history_publish_confirmed],
	['Publication archived', m.publication_history_archived],
	['Publication activity', m.publication_history_activity]
]);

export function publicationHistorySummary(summary: string): string {
	return plainWords.get(summary)?.() ?? serverText(summary);
}
