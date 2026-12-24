import { m } from '#lib/paraglide/messages.js';
import type { VideoPreparationStage } from '#lib/video/types.ts';

/** Everything is sent; what takes the next seconds is the server looking at the file. */
export function uploadIsBeingChecked(stage: VideoPreparationStage | null): boolean {
	return stage === 'finalizing' || stage === 'processing';
}

/** What an upload is doing now, in the same words wherever a file is added. */
export function uploadStageLabel(stage: VideoPreparationStage | null, video: boolean): string {
	switch (stage) {
		case 'inspecting':
			return m.video_upload_inspecting();
		case 'remuxing':
			return m.video_upload_remuxing();
		case 'compressing':
			return m.video_upload_compressing();
		case 'finalizing':
		case 'processing':
			return video ? m.video_upload_inspecting() : m.video_upload_finalizing();
		default:
			return video ? m.video_upload_uploading() : m.common_uploading();
	}
}
