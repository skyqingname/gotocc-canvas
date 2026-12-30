import { preloadableLazy } from "@/lib/preloadable-lazy";

export const VideoPlayer = preloadableLazy(() => import("@/components/video-player").then((module) => ({ default: module.VideoPlayer })));
