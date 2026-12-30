const navigation = globalThis.performance?.getEntriesByType?.("navigation")[0] as PerformanceNavigationTiming | undefined;
const protocol = navigation?.nextHopProtocol;
export const multiplexed = protocol === "h2" || protocol === "h3";
const MAX_ACTIVE_PRELOADS = multiplexed ? 16 : protocol === "http/1.1" ? 6 : 4;
const MAX_BACKGROUND_PRELOADS = 3;
function editorPreloadLimit() {
    if (!multiplexed) return MAX_ACTIVE_PRELOADS;
    const connection = (globalThis.navigator as Navigator & { connection?: { saveData?: boolean; effectiveType?: string } })?.connection;
    if (connection?.saveData || connection?.effectiveType === "2g" || connection?.effectiveType === "slow-2g") return MAX_ACTIVE_PRELOADS;
    // 长往返时延本身也会让浏览器报告 3G，此时采用较小的并发窗口。
    return connection?.effectiveType === "3g" ? 32 : 48;
}

export class PageResourceError extends Error {
    constructor(
        readonly resource: string,
        message: string,
        readonly status?: number,
        cause?: unknown,
    ) {
        super(message, { cause });
        this.name = "PageResourceError";
    }
}

export type ModuleLoadPriority = { foreground: boolean; canvasEditor?: boolean };

type Download = {
    owners: Set<ModuleLoadPriority>;
    start: () => void;
    promise: Promise<void>;
};

const foreground: ModuleLoadPriority = { foreground: true };
let currentPriority = foreground;
const warmedScripts = new Set<string>();
const requests = new Map<string, Download>();
const queue: Download[] = [];
const active = new Set<Download>();

export function withModuleLoadPriority<T>(priority: ModuleLoadPriority, load: () => Promise<T>): Promise<T> {
    const previous = currentPriority;
    currentPriority = priority;
    try {
        // Vite's generated helper captures the priority before its first await.
        return load();
    } finally {
        currentPriority = previous;
    }
}

export function prioritizeModuleLoad(priority: ModuleLoadPriority) {
    priority.foreground = true;
    drain();
}

/** Validate transport before native import, which can cache a failed module for this document. */
export async function warmPreloadResources(urls: string[]) {
    const priority = currentPriority;
    const pending = urls.map((url) => {
        if (warmedScripts.has(url)) return;
        let download = requests.get(url);
        if (!download) {
            let start!: () => void;
            const promise = new Promise<void>((resolve, reject) => {
                start = () => {
                    void fetchResource(url, isForeground(download!))
                        .finally(() => {
                            active.delete(download!);
                            requests.delete(url);
                            drain();
                        })
                        .then(resolve, reject);
                };
            });
            download = { owners: new Set(), start, promise };
            requests.set(url, download);
            queue.push(download);
        }
        download.owners.add(priority);
        return download.promise;
    });
    drain();
    await Promise.all(pending);
    // 同一文档内 Vite 会复用已加载的模块。整组成功才记住脚本，样式仍允许移除后重试。
    for (const url of urls) if (url.endsWith(".js")) warmedScripts.add(url);
}

function isForeground(download: Download) {
    return [...download.owners].some((owner) => owner.foreground);
}

function drain() {
    // 仅已确认打开的编辑器可以使用额外的并发。悬停、列表预取和助手仍共用原有的后台配额。
    const limit = editorPreloadLimit();
    while (active.size < limit && queue.length) {
        const expanded = active.size >= MAX_ACTIVE_PRELOADS;
        const next = expanded ? queue.findIndex((download) => [...download.owners].some((owner) => owner.foreground && owner.canvasEditor)) : queue.findIndex(isForeground);
        if (expanded && next === -1) return;
        if (next === -1 && [...active].filter((download) => !isForeground(download)).length >= MAX_BACKGROUND_PRELOADS) return;
        const [download] = queue.splice(next === -1 ? 0 : next, 1);
        active.add(download);
        download.start();
    }
}

async function fetchResource(url: string, foreground: boolean) {
    const expectedType = new URL(url).pathname.endsWith(".css") ? /^text\/css(?:;|$)/i : /(?:javascript|ecmascript)/i;
    for (let attempt = 0; attempt < 3; attempt += 1) {
        let retryable = true;
        try {
            const response = await fetch(url, { credentials: "same-origin", priority: foreground ? "high" : "low" });
            if (!response.ok) {
                retryable = response.status >= 500 || response.status === 408 || response.status === 429;
                await response.body?.cancel().catch(() => undefined);
                throw new PageResourceError(url, `页面资源读取失败（${response.status}）`, response.status);
            }
            const type = response.headers.get("Content-Type") || "";
            if (!expectedType.test(type)) {
                retryable = false;
                await response.body?.cancel().catch(() => undefined);
                throw new PageResourceError(url, "页面资源返回了错误的脚本或样式类型", response.status);
            }
            // Complete the body so the subsequent module/link load can reuse the immutable HTTP cache.
            await response.arrayBuffer();
            return;
        } catch (error) {
            if (!retryable || attempt === 2 || globalThis.navigator?.onLine === false) {
                throw error instanceof PageResourceError ? error : new PageResourceError(url, "页面资源下载中断", undefined, error);
            }
            await new Promise((resolve) => setTimeout(resolve, 250 * (attempt + 1)));
        }
    }
}
