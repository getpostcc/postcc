<script module lang="ts">
  import type { PreviewPlatform, PreviewPlatformKey } from "./model";

  // Drawn as what each network makes of a post: a blog or forum post, a line in
  // a live chat, or a picture with a title.
  const channelPreviewKinds = {
    dribbble: "shot",
    kick: "chat",
    tumblr: "post",
    twitch: "chat",
    whop: "post",
  } as const satisfies Partial<Record<PreviewPlatform, string>>;

  type ChannelPlatform = keyof typeof channelPreviewKinds;

  export function isChannelPlatform(platform: PreviewPlatformKey): platform is ChannelPlatform {
    return Object.hasOwn(channelPreviewKinds, platform);
  }
</script>

<script lang="ts">
  import { previewLabels } from "./labels";
  import "./brand-accents.css";
  import { previewEditing } from "./editing";
  import type { PreviewModel } from "./model";
  import PreviewAttachment from "./PreviewAttachment.svelte";
  import PreviewAvatar from "./PreviewAvatar.svelte";
  import PreviewMedia from "./PreviewMedia.svelte";
  import RichText from "./RichText.svelte";
  const t = previewLabels();

  const editing = previewEditing();

  interface Props {
    model: PreviewModel;
    platform: ChannelPlatform;
    compact?: boolean;
  }

  let { model, platform, compact = false }: Props = $props();
  const kind = $derived(channelPreviewKinds[platform]);
  const primary = $derived(model.segments[0] ?? { id: "primary", text: "" });
  const media = $derived(primary.media ?? model.media);
  const card = $derived(media.length === 0 ? (primary.card ?? model.card) : undefined);
  const name = $derived(model.identity.displayName || t().yourName);
</script>

{#snippet title()}
  {#if kind === "shot" || model.title}
    <h2 dir="auto">
      {#if editing()?.title}{@render editing()!.title!(model.title ?? "", primary)}{:else}{model.title || t().untitledPost}{/if}
    </h2>
  {/if}
{/snippet}

{#snippet words()}
  {#if editing()?.text}
    <div class="words">{@render editing()!.text(primary)}</div>
  {:else if primary.text}
    <p class="words" dir="auto">
      <RichText text={primary.text} {platform} mentions={primary.mentions} />
    </p>
  {/if}
{/snippet}

<article class={["channel-preview", kind, compact && "compact"]}>
  {#if kind === "chat" && model.streamTitle}
    <div class="stream">
      <PreviewAvatar identity={model.identity} size={48} />
      <div>
        <strong><bdi>{name}</bdi></strong>
        <div class="stream-title">{@render words()}</div>
      </div>
    </div>
  {:else if kind === "chat"}
    {#each ["62%", "44%"] as width (width)}
      <span class="other-message" style:width aria-hidden="true"></span>
    {/each}
    <div class="message">
      <PreviewAvatar identity={model.identity} size={24} />
      <div>
        <strong><bdi>{name}</bdi></strong>
        {@render words()}
      </div>
    </div>
  {:else if kind === "shot"}
    <PreviewMedia media={media.slice(0, 1)} layout="single" emptyLabel={t().photoPreview} segment={primary} />
    {@render title()}
    <div class="byline">
      <PreviewAvatar identity={model.identity} size={24} />
      <strong><bdi>{name}</bdi></strong>
    </div>
    {@render words()}
  {:else}
    <div class="byline">
      <PreviewAvatar identity={model.identity} size={40} />
      <strong><bdi>{name}</bdi></strong><span>{model.createdAtLabel ?? t().now}</span>
    </div>
    {#if platform === "tumblr"}<PreviewMedia {media} segment={primary} />{/if}
    {@render title()}
    {@render words()}
    {#if platform !== "tumblr"}<PreviewMedia {media} segment={primary} />{/if}
    {#if card}<PreviewAttachment {card} segment={primary} {platform} />{/if}
    <!-- Tumblr's API agreement asks for these words wherever its content is shown. -->
    {#if platform === "tumblr"}<p class="powered" translate="no">Powered by Tumblr</p>{/if}
  {/if}
</article>

<style>
  .channel-preview {
    --native-fg: light-dark(#17191c, #f2f3f5);
    --native-muted: light-dark(#5c6470, #a3abb6);
    --native-border: light-dark(#dfe3e8, #33383f);
    --native-surface: light-dark(#fff, #17191d);
    --native-soft: light-dark(#eef1f4, #262a30);
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 0.75rem;
    width: min(100%, 38rem);
    border: 1px solid var(--native-border);
    border-radius: 0.75rem;
    background: var(--native-surface);
    color: var(--native-fg);
    padding: 1rem;
    font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif;
  }

  .compact {
    padding: 0.75rem;
  }

  h2,
  p {
    margin: 0;
    overflow-wrap: anywhere;
    text-align: start;
    unicode-bidi: plaintext;
  }

  h2 {
    font-size: 1.2rem;
    font-weight: 700;
    line-height: 1.3;
  }

  p {
    white-space: pre-wrap;
  }

  .words {
    font-size: 0.94rem;
    line-height: 1.55;
  }

  .byline {
    display: flex;
    align-items: center;
    gap: 0.55rem;
    min-width: 0;
    font-size: 0.85rem;
  }

  .byline strong {
    overflow: hidden;
    font-weight: 600;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .byline span,
  .powered {
    flex: none;
    color: var(--native-muted);
  }

  .powered {
    font-size: 0.8rem;
  }

  .shot :global(:is(.single-media, .empty-media)) {
    border-radius: 0.5rem;
  }

  .shot :global(:is(.media-tile, .empty-media)) {
    aspect-ratio: 4 / 3;
  }

  /* The placeholder's own height would push 4:3 wider than the card. */
  .shot :global(.empty-media) {
    min-height: 0;
  }

  .chat {
    align-content: end;
  }

  /* Chat gets one line: breaks in the text become spaces. */
  .chat p {
    white-space: normal;
  }

  .other-message {
    height: 0.6rem;
    border-radius: 0.3rem;
    background: var(--native-soft);
  }

  .message,
  .stream {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
    gap: 0.55rem;
  }

  .stream {
    align-items: center;
    gap: 0.75rem;
  }

  .stream-title :global(*) {
    font-weight: 600;
  }

  .message strong {
    display: block;
    color: var(--openpost-preview-accent-twitch-name);
    font-size: 0.88rem;
    line-height: 1.5rem;
  }

  :global(.platform-kick) .message strong {
    color: var(--openpost-preview-accent-kick-name);
  }
</style>
