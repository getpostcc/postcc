<!--
	The publish page while its files are on their way: the same sheet, preview
	column and action bar as `compose/simple-composer.svelte`, so nothing moves
	when the real page takes its place.
-->
<script lang="ts">
	import { Skeleton } from '@openpost/ui/components/skeleton';
	import { m } from '#lib/paraglide/messages.js';
</script>

<div
	class="flex min-h-0 flex-1 flex-col max-md:h-[calc(100dvh-3rem-env(safe-area-inset-top)-var(--mobile-bottom-nav-clearance,0px))] max-md:flex-none"
	role="status"
	aria-busy="true"
	data-testid="composer-frame"
>
	<span class="sr-only">{m.common_loading()}</span>
	<div class="min-h-0 flex-1 overflow-hidden bg-muted/40">
		<div
			class="mx-auto grid w-full max-w-7xl grid-cols-[minmax(0,1fr)] gap-6 px-3 py-4 md:px-8 md:py-8 lg:grid-cols-[minmax(0,1fr)_23rem] lg:gap-8"
		>
			<div class="min-w-0 rounded-2xl border bg-card px-4 pt-5 pb-7 shadow-xs md:px-9 md:pt-8">
				<p class="mb-6 text-xl font-semibold tracking-tight md:mb-7 md:text-2xl">
					{m.common_new_post()}
				</p>
				<Skeleton class="h-5 w-24" />
				<div class="mt-4 flex flex-wrap gap-2">
					<Skeleton class="h-12 w-40 rounded-xl" />
					<Skeleton class="h-12 w-40 rounded-xl max-sm:hidden" />
				</div>
				<Skeleton class="mt-10 h-5 w-24" />
				<Skeleton class="mt-4 h-28 w-full" />
				<Skeleton class="mt-10 h-5 w-24" />
				<Skeleton class="mt-4 h-36 w-full" />
			</div>
			<div class="hidden rounded-2xl border bg-card p-4 shadow-xs lg:block">
				<Skeleton class="h-5 w-32" />
				<Skeleton class="mt-4 h-72 w-full" />
			</div>
		</div>
	</div>
	<div class="shrink-0 border-t bg-background px-4 py-2 md:px-8 md:py-3">
		<div class="mx-auto flex w-full max-w-7xl justify-end gap-3">
			<Skeleton class="h-11 w-24" />
			<Skeleton class="h-11 w-36" />
		</div>
	</div>
</div>
