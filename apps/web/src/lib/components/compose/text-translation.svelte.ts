import { SvelteMap } from 'svelte/reactivity';
import type { SocialAccount } from '#lib/api/client.ts';
import { ApiProblem } from '#lib/errors.ts';
import { getCurrentLocale } from '#lib/i18n.ts';
import { m } from '#lib/paraglide/messages.js';
import { translatePostCopy } from '#lib/post-builder/client.ts';
import { serverText } from '#lib/server-text.svelte.ts';
import { dismissToast, showToast } from '#lib/toast.ts';
import type { ComposerHost } from './composer-host';
import { type PostItem, type VariantPost, normalizeVariantRecord } from './draft-utils';
import {
	type TranslationPiece,
	planTranslation,
	translationLanguageName
} from './translation-fields';

/** A title an account shows beside the text, such as a YouTube title. */
export interface TranslationTitle {
	account: SocialAccount;
	key: string;
	value: string;
	maxCharacters?: number;
}

interface TranslationSources {
	titles: () => TranslationTitle[];
	setTitle: (account: SocialAccount, key: string, value: string) => void;
	/** The tightest text limit of the chosen accounts. */
	textLimit: () => number | undefined;
}

type Target =
	| { kind: 'text' }
	| { kind: 'variant'; accountId: string }
	| { kind: 'title'; account: SocialAccount; key: string };

interface TranslationUndo {
	postKey: string;
	changes: Array<{ target: Target; after: string }>;
	post: PostItem;
	variants: Array<{ accountId: string; variant: VariantPost }>;
	titles: TranslationTitle[];
	toastId: string | number;
}

type TextTranslationHost = Pick<
	ComposerHost,
	| 'posts'
	| 'variants'
	| 'selectedWorkspaceId'
	| 'selectedAccounts'
	| 'getVariantContent'
	| 'getVariantPost'
	| 'handleVariantChange'
	| 'setPostContent'
	| 'scheduleAutoSave'
>;

// Refusals the author can act on keep the server's wording; anything else gets one plain line.
const EXPLAINED_STATUSES = new Set([402, 429, 503]);

/** Why a translation failed, in words the author can act on. */
export function translationErrorText(cause: unknown): string {
	return cause instanceof ApiProblem && cause.detail && EXPLAINED_STATUSES.has(cause.status)
		? serverText(cause.detail)
		: m.compose_translate_failed();
}

/**
 * AI translation of a post: its text, each account's own version of the text
 * and the titles are translated together, with one toast-driven undo step.
 */
export class ComposerTextTranslation {
	private readonly host: TextTranslationHost;
	private readonly sources: TranslationSources;

	translating = $state(false);

	private undo = $state.raw<TranslationUndo | null>(null);

	private read = (postKey: string, target: Target): string | null => {
		if (target.kind === 'title')
			return (
				this.sources
					.titles()
					.find((title) => title.account.id === target.account.id && title.key === target.key)
					?.value ?? null
			);
		const post = this.host.posts.find((candidate) => candidate.key === postKey);
		if (!post) return null;
		return target.kind === 'variant'
			? this.host.getVariantContent(target.accountId, postKey)
			: post.content;
	};

	private pieces = (post: PostItem): TranslationPiece<Target>[] => {
		const limit = this.sources.textLimit();
		const pieces: TranslationPiece<Target>[] = [
			{
				target: { kind: 'text' },
				text: post.content,
				// A text that fits every account now should still fit after translation.
				maxCharacters: limit && post.content.length <= limit ? limit : undefined
			}
		];
		for (const account of this.host.selectedAccounts) {
			const own = this.host.getVariantContent(account.id, post.key);
			if (own !== null)
				pieces.push({ target: { kind: 'variant', accountId: account.id }, text: own });
		}
		for (const title of this.sources.titles())
			pieces.push({
				target: { kind: 'title', account: title.account, key: title.key },
				text: title.value,
				maxCharacters: title.maxCharacters
			});
		return pieces;
	};

	/** Whether the post at this position has any copy to translate. */
	hasCopy = (index: number): boolean => {
		const post = this.host.posts[index];
		return !!post && this.pieces(post).some((piece) => piece.text.trim());
	};

	private clearUndo = () => {
		if (!this.undo) return;
		dismissToast(this.undo.toastId);
		this.undo = null;
	};

	private stillTranslated = (undo: TranslationUndo): boolean =>
		undo.changes.every((change) => this.read(undo.postKey, change.target) === change.after);

	private undoTranslation = () => {
		const undo = this.undo;
		if (!undo) return;
		this.undo = null;
		dismissToast(undo.toastId);
		if (!this.stillTranslated(undo)) return;
		this.host.posts = this.host.posts.map((post) =>
			post.key === undo.postKey ? structuredClone($state.snapshot(undo.post)) : post
		);
		if (undo.variants.length) {
			const next = new SvelteMap(this.host.variants);
			for (const { accountId, variant } of undo.variants) {
				const record = normalizeVariantRecord(next.get(accountId), this.host.posts);
				next.set(accountId, {
					...record,
					[undo.postKey]: structuredClone($state.snapshot(variant))
				});
			}
			this.host.variants = next;
		}
		for (const title of undo.titles) this.sources.setTitle(title.account, title.key, title.value);
		this.host.scheduleAutoSave();
	};

	handleUndoShortcut = (event: KeyboardEvent) => {
		if (!this.undo || event.shiftKey || event.altKey) return;
		if (!(event.metaKey || event.ctrlKey) || event.key.toLowerCase() !== 'z') return;
		event.preventDefault();
		event.stopPropagation();
		this.undoTranslation();
	};

	translate = async (language: string, index = 0) => {
		if (this.translating) return;
		const post = this.host.posts[index];
		if (!post) return;
		const pieces = this.pieces(post);
		const plan = planTranslation(pieces);
		if (!plan.batches.length) return;
		this.clearUndo();
		this.translating = true;
		const workspaceId = this.host.selectedWorkspaceId;
		const languageName = translationLanguageName(language, getCurrentLocale());
		try {
			const translated = new SvelteMap<string, string>();
			for (const fields of plan.batches)
				for (const field of await translatePostCopy({ workspaceId, language, fields }))
					translated.set(field.key, field.text);
			if (workspaceId !== this.host.selectedWorkspaceId) return;
			// An edit made while the translation was on its way wins.
			if (
				pieces.some(
					(piece) => piece.text.trim() && this.read(post.key, piece.target) !== piece.text
				)
			)
				return;
			const previousPost = structuredClone($state.snapshot(post));
			const previousTitles = this.sources.titles().map((title) => ({ ...title }));
			const previousVariants: TranslationUndo['variants'] = [];
			const changes: TranslationUndo['changes'] = [];
			const position = this.host.posts.findIndex((candidate) => candidate.key === post.key);
			for (const [key, targets] of plan.targets) {
				const text = translated.get(key);
				if (!text?.trim()) continue;
				for (const target of targets) {
					if (this.read(post.key, target) === text) continue;
					if (target.kind === 'text') this.host.setPostContent(position, text);
					else if (target.kind === 'title') this.sources.setTitle(target.account, target.key, text);
					else {
						const variant = this.host.getVariantPost(target.accountId, post.key);
						if (variant)
							previousVariants.push({
								accountId: target.accountId,
								variant: structuredClone($state.snapshot(variant))
							});
						this.host.handleVariantChange(target.accountId, position, text);
					}
					changes.push({ target, after: text });
				}
			}
			if (!changes.length) {
				showToast(m.compose_translate_unchanged({ language: languageName }), 'neutral');
				return;
			}
			this.host.scheduleAutoSave();
			const toastId = showToast(m.compose_translated_toast({ language: languageName }), 'success', {
				actionLabel: m.common_undo(),
				onAction: this.undoTranslation,
				duration: 10000
			});
			this.undo = {
				postKey: post.key,
				changes,
				post: previousPost,
				variants: previousVariants,
				titles: previousTitles,
				toastId
			};
		} catch (cause) {
			showToast(translationErrorText(cause), 'error');
		} finally {
			this.translating = false;
		}
	};

	constructor(host: TextTranslationHost, sources: TranslationSources) {
		this.host = host;
		this.sources = sources;
		// An edit after translating makes Undo ambiguous; the editor's own history takes over.
		$effect(() => {
			const undo = this.undo;
			if (undo && !this.stillTranslated(undo)) this.clearUndo();
		});
	}
}
