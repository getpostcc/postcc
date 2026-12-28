import type { VideoPreparationProgress, VideoPreparationStage } from '#lib/video/types.ts';

/** How far the whole upload is when a stage begins and when it ends. */
const stages = {
	inspecting: [0, 0.02],
	remuxing: [0.02, 0.1],
	compressing: [0.1, 0.5],
	uploading: [0, 0.85],
	finalizing: [0.85, 0.85],
	processing: [0.85, 1]
} satisfies Record<VideoPreparationStage, [start: number, end: number]>;

/**
 * One count for a whole upload. Preparing a video, sending it and checking it each report their
 * own 0–100%; shown as they come, the number would reach the end and start again. Here it only
 * moves forward. A file that is not a video is only sent, so sending it is all there is.
 */
export function overallProgress(
	video: boolean,
	report: (progress: VideoPreparationProgress) => void
): (progress: VideoPreparationProgress) => void {
	let reached = 0;
	let sendingFrom: number | undefined;
	return (progress) => {
		let [start, end] = stages[progress.stage];
		if (!video) end = 1;
		if (progress.stage === 'uploading') start = sendingFrom ??= reached;
		const fraction = Math.max(0, Math.min(1, progress.fraction));
		reached = Math.max(reached, start + (end - start) * fraction);
		report({ ...progress, fraction: reached });
	};
}
