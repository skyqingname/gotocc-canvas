import { preloadableLazy } from "@/lib/preloadable-lazy";

export const VideoPlayer = preloadableLazy(async () => ({ default: (await import("@/components/video-player")).VideoPlayer }));
