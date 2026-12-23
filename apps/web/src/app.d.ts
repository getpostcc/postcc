/// <reference types="vite-plugin-pwa/client" />
// See https://svelte.dev/docs/kit/types#app.d.ts
// for information about these interfaces
import './lib/browser-capabilities';
import '@webgpu/types';

declare global {
	interface Window {
		/** Set by app.html: recovers when one of the app's first scripts fails to load. */
		appEntryRecovery: (event: PromiseRejectionEvent) => void;
	}
	namespace App {
		// interface Error {}
		// interface Locals {}
		// interface PageData {}
		interface PageState {
			workflowApprovalLink?: string;
		}
		// interface Platform {}
	}
}

export {};
