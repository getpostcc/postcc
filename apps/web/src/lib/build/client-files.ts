import type { Rolldown } from 'vite';

// Left alone, the bundler writes one file for every different set of pages that share a module. The
// publish page then needs about 400 files, most of them a single translated sentence.
//
// The groups below go from what every page needs to what fewer pages need. Each takes the modules it
// names and everything they import that no earlier group took. A file therefore only imports files of
// earlier groups, and no two files can wait for each other. Merging by size
// (`entriesAwareMergeThreshold`) does not keep that promise: it produced files that import each other.
//
// A page that needs one module of a group downloads the whole group. Before adding a module here,
// look at the pages that would come to need it.

/**
 * SvelteKit fills this in from the page's HTML before anything else runs: other files read the app's
 * version and base path from it the moment they are imported. The helper that imports them stays with it.
 */
const startData = /runtime\/client\/payload\.js$|vite\/preload-helper\.js$/;

/** SvelteKit itself and `hooks.client.ts`, whose `init` has to run before the first page is imported. */
const start =
	/runtime\/client\/client-entry\.js$|client-optimized\/app\.js$|src\/hooks\.client\.ts$/;

/** The frame every address shows, signed in or not. */
const everyPage = /src\/routes\/\+(?:layout|error)\.svelte$/;

/** Where people arrive before they sign in, with the form controls these pages share with the app. */
const signedOut =
	/src\/routes\/(?:\+page\.(?:svelte|ts)|(?:login|register)\/\+page\.svelte)$|packages\/ui\/dist\/components\/(?:checkbox|input|label|radio-group)\/|components\/field-feedback\.svelte$/;

/**
 * Words such as "Save" and "Could not save" that several pages use. Texts import nothing but the
 * language. They come before the frame of the app, so that a password page does not need the frame.
 */
const sharedWords = /paraglide\/messages\/(?:common|settings)_/;

/** The menu and header around every page of a team. */
const teamFrame = /components\/(?:workspace-shell|command-palette\/command-palette-host)\.svelte$/;

/**
 * Words about a post's results, replies, review and plan. Most pages name one or two of them, each
 * page a different pair, so on their own nearly every word would be a file.
 */
const postWords =
	/paraglide\/messages\/(?:analytics|engagement|grow|messages|posting_plan|publication_delivery|review|workflows)_/;

// SvelteKit keeps a file of its own apart, at priority 0. It has to choose first.
export const clientFileGroups: Rolldown.CodeSplittingGroup[] = [
	{ name: 'start-data', test: startData, priority: -1 },
	{ name: 'start', test: start, priority: -2 },
	{ name: 'every-page', test: everyPage, priority: -3 },
	{ name: 'signed-out', test: signedOut, priority: -4 },
	{ name: 'shared-words', test: sharedWords, minShareCount: 3, priority: -5 },
	{ name: 'team-frame', test: teamFrame, priority: -6 },
	{ name: 'post-words', test: postWords, minShareCount: 4, priority: -7 }
];
