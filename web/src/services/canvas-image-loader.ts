import { getActiveUserScope } from "@/lib/user-scope";

const MAX_ACTIVE_IMAGE_PREPARATIONS = 4;
const HIGH_PRIORITY_IMAGE_LIMIT = 10;
const IMAGE_PREPARATION_TIMEOUT_MS = 60_000;
const MAX_CACHED_IMAGES = 48;
const MAX_CACHED_PIXELS = 16_000_000;
const IMAGE_CACHE_TTL_MS = 60_000;

type SharedPreparation = { controller: AbortController; promise: Promise<HTMLImageElement>; consumers: number };
const preparations = new Map<string, SharedPreparation>();
const preparedImages = new Map<string, { image: HTMLImageElement; pixels: number; expiresAt: number }>();
let preparedPixels = 0;
let preparationScope = "";

/** Share work across nodes and LOD remounts without letting one consumer cancel the others. */
export function prepareCanvasImage(src: string, signal: AbortSignal, timeoutMs = IMAGE_PREPARATION_TIMEOUT_MS, fetchPriority: "auto" | "high" = "auto"): Promise<HTMLImageElement> {
    if (signal.aborted) return Promise.reject(abortError());
    const scope = getActiveUserScope();
    if (scope !== preparationScope) {
        preparationScope = scope;
        preparedImages.clear();
        preparedPixels = 0;
        for (const pending of preparations.values()) pending.controller.abort();
        preparations.clear();
    }
    for (const [key, value] of preparedImages) {
        if (value.expiresAt <= Date.now()) {
            preparedPixels -= value.pixels;
            preparedImages.delete(key);
        }
    }
    const cached = preparedImages.get(src);
    if (cached) {
        preparedImages.delete(src);
        preparedImages.set(src, cached);
        return Promise.resolve(cached.image);
    }
    let pending = preparations.get(src);
    if (!pending) {
        const controller = new AbortController();
        const entry: SharedPreparation = { controller, consumers: 0, promise: enqueueCanvasImage(src, controller.signal, timeoutMs, fetchPriority) };
        entry.promise = entry.promise
            .then((image) => {
                if (controller.signal.aborted || scope !== getActiveUserScope() || preparations.get(src) !== entry) throw abortError();
                const pixels = image.naturalWidth * image.naturalHeight;
                if (pixels > 0 && pixels <= MAX_CACHED_PIXELS && !src.startsWith("blob:")) {
                    while (preparedImages.size >= MAX_CACHED_IMAGES || preparedPixels + pixels > MAX_CACHED_PIXELS) {
                        const oldest = preparedImages.keys().next().value;
                        if (oldest === undefined) break;
                        preparedPixels -= preparedImages.get(oldest)!.pixels;
                        preparedImages.delete(oldest);
                    }
                    preparedImages.set(src, { image, pixels, expiresAt: Date.now() + IMAGE_CACHE_TTL_MS });
                    preparedPixels += pixels;
                }
                return image;
            })
            .finally(() => {
                if (preparations.get(src) === entry) preparations.delete(src);
            });
        pending = entry;
        preparations.set(src, pending);
    }
    const shared = pending;
    shared.consumers += 1;
    return new Promise((resolve, reject) => {
        let settled = false;
        const finish = (image?: HTMLImageElement, error?: unknown) => {
            if (settled) return;
            settled = true;
            signal.removeEventListener("abort", onAbort);
            shared.consumers -= 1;
            if (error !== undefined) reject(error);
            else resolve(image!);
        };
        const onAbort = () => {
            finish(undefined, abortError());
            // React can immediately remount the same image. Allow that consumer
            // to join before cancelling an otherwise unreferenced job.
            queueMicrotask(() => {
                if (shared.consumers === 0 && preparations.get(src) === shared) {
                    preparations.delete(src);
                    shared.controller.abort();
                }
            });
        };
        signal.addEventListener("abort", onAbort, { once: true });
        shared.promise.then(
            (image) => finish(image),
            (error) => finish(undefined, error),
        );
    });
}

type ImagePreparationJob = {
    src: string;
    fetchPriority: "auto" | "high";
    signal: AbortSignal;
    resolve: (image: HTMLImageElement) => void;
    reject: (error: unknown) => void;
    started: boolean;
    settled: boolean;
    image?: HTMLImageElement;
    timeout?: ReturnType<typeof setTimeout>;
    timeoutMs: number;
    onAbort: () => void;
    highPriority: boolean;
};

const queue: ImagePreparationJob[] = [];
let activePreparations = 0;
let activeHighPriorityPreparations = 0;

// 正在真正下载/解码的图片地址。普通图片最多 MAX_ACTIVE_IMAGE_PREPARATIONS 个，高优先级缩略图在 h2/h3 下单独放宽。
// 加载骨架只给这些节点播放微光：排队中的上百个节点若同时播放整块尺寸的动画图层，平移缩放会明显掉帧。
const activeSources = new Map<string, number>();
const activeListeners = new Set<() => void>();

function markActiveSource(src: string, delta: 1 | -1) {
    const next = (activeSources.get(src) || 0) + delta;
    if (next > 0) activeSources.set(src, next);
    else activeSources.delete(src);
    activeListeners.forEach((listener) => listener());
}

export function subscribeCanvasImageActivity(listener: () => void) {
    activeListeners.add(listener);
    return () => activeListeners.delete(listener);
}

export function isCanvasImageActive(src: string) {
    return Boolean(src && activeSources.has(src));
}

/** Load and decode one image under a shared concurrency budget. Queued work is cancellable. */
function enqueueCanvasImage(src: string, signal: AbortSignal, timeoutMs: number, fetchPriority: "auto" | "high"): Promise<HTMLImageElement> {
    if (signal.aborted) return Promise.reject(abortError());
    return new Promise((resolve, reject) => {
        const job: ImagePreparationJob = { src, fetchPriority, signal, resolve, reject, started: false, settled: false, timeoutMs, onAbort: () => {}, highPriority: fetchPriority === "high" };
        job.onAbort = () => {
            if (job.settled) return;
            if (!job.started) {
                const index = queue.indexOf(job);
                if (index >= 0) queue.splice(index, 1);
                settle(job, undefined, abortError());
                return;
            }
            job.image?.removeAttribute("src");
            settle(job, undefined, abortError());
        };
        signal.addEventListener("abort", job.onAbort, { once: true });
        queue.push(job);
        pump();
    });
}

function highPriorityImageLimit() {
    if (typeof performance === "undefined" || typeof location === "undefined") return MAX_ACTIVE_IMAGE_PREPARATIONS;
    const entries = performance.getEntriesByType("resource") as PerformanceResourceTiming[];
    const protocols = new Set(entries.filter((entry) => entry.name.startsWith(location.origin)).map((entry) => entry.nextHopProtocol));
    return protocols.has("h2") || protocols.has("h3") ? HIGH_PRIORITY_IMAGE_LIMIT : MAX_ACTIVE_IMAGE_PREPARATIONS;
}

export function canvasImagePreparationStats() {
    return { active: activePreparations, queued: queue.length, limit: highPriorityImageLimit() };
}

function pump() {
    while (queue.length) {
        const highLimit = highPriorityImageLimit();
        const highIndex = queue.findIndex((job) => job.highPriority && !job.settled && !job.signal.aborted);
        const normalIndex = queue.findIndex((job) => !job.highPriority && !job.settled && !job.signal.aborted);
        const index = highIndex >= 0 && activeHighPriorityPreparations < highLimit ? highIndex : normalIndex >= 0 && activePreparations - activeHighPriorityPreparations < MAX_ACTIVE_IMAGE_PREPARATIONS ? normalIndex : -1;
        if (index < 0) break;
        const [job] = queue.splice(index, 1);
        if (!job || job.settled || job.signal.aborted) {
            if (job) settle(job, undefined, abortError());
            continue;
        }
        job.started = true;
        activePreparations += 1;
        if (job.highPriority) activeHighPriorityPreparations += 1;
        markActiveSource(job.src, 1);
        job.timeout = setTimeout(() => {
            job.image?.removeAttribute("src");
            settle(job, undefined, new Error("图片加载或解码超时"));
        }, job.timeoutMs);

        const image = new Image();
        job.image = image;
        image.fetchPriority = job.fetchPriority;
        image.decoding = "async";
        image.onload = () => {
            if (job.settled || job.signal.aborted) return;
            image.onload = null;
            void image.decode().then(
                () => settle(job, image),
                (error) => settle(job, undefined, error),
            );
        };
        image.onerror = () => settle(job, undefined, new Error("图片加载失败"));
        image.src = job.src;
        if (image.complete && image.naturalWidth > 0) image.onload?.call(image, new Event("load"));
    }
}

function settle(job: ImagePreparationJob, image?: HTMLImageElement, error?: unknown) {
    if (job.settled) return;
    job.settled = true;
    job.signal.removeEventListener("abort", job.onAbort);
    if (job.timeout) clearTimeout(job.timeout);
    if (job.image) {
        job.image.onload = null;
        job.image.onerror = null;
    }
    if (job.started) {
        activePreparations = Math.max(0, activePreparations - 1);
        if (job.highPriority) activeHighPriorityPreparations = Math.max(0, activeHighPriorityPreparations - 1);
        markActiveSource(job.src, -1);
        pump();
    }
    if (error !== undefined) job.reject(error);
    else if (image) job.resolve(image);
    else job.reject(new Error("图片准备未完成"));
}

function abortError() {
    return new DOMException("图片准备已取消", "AbortError");
}
