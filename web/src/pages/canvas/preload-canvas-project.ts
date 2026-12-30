import { intersectsCanvasBounds } from "@/lib/canvas/canvas-node-visibility";
import { canvasNodeBounds } from "@/lib/canvas/canvas-spatial-index";
import { getResourceAccess, resolveResourceAccessURL } from "@/services/api/resources";
import { prepareCanvasImage } from "@/services/canvas-image-loader";
import { hasRemoteUserDataSyncSession, loadCanvasProjectForEditing } from "@/services/user-data-sync";
import { useCanvasStore, type CanvasProject } from "@/stores/canvas/use-canvas-store";
import { CanvasNodeType } from "@/types/canvas";

const MAX_PREVIEW_IMAGES = 16;

type CanvasProjectImageSession = { controller: AbortController; transferred: boolean; adopted: boolean };
const imageSessions = new Map<string, CanvasProjectImageSession>();

function projectImageSession(id: string, signal?: AbortSignal) {
    const existing = imageSessions.get(id);
    if (existing) return existing;
    const session: CanvasProjectImageSession = { controller: new AbortController(), transferred: false, adopted: false };
    imageSessions.set(id, session);
    if (signal) {
        if (signal.aborted) session.controller.abort();
        else signal.addEventListener("abort", () => session.controller.abort(), { once: true });
    }
    return session;
}

/** Route fallback and the editor share one image session when the path stays on the same canvas. */
export function transferCanvasProjectPreload(id: string) {
    const session = imageSessions.get(id);
    if (session) session.transferred = true;
}

export function adoptCanvasProjectPreload(id: string) {
    const session = imageSessions.get(id);
    if (!session) return () => undefined;
    session.adopted = true;
    return () => {
        if (imageSessions.get(id) !== session) return;
        session.controller.abort();
        imageSessions.delete(id);
    };
}

export function cancelCanvasProjectPreload(id: string) {
    const session = imageSessions.get(id);
    if (!session) return;
    session.controller.abort();
    imageSessions.delete(id);
}

// 未点击时只合并请求缩略图地址。确认进入后才借用节点的下载、解码队列，离开即释放。
export function warmCanvasImages(project: CanvasProject, signal?: AbortSignal, projectId?: string) {
    const { x, y, k } = project.viewport ?? { x: 0, y: 0, k: 1 };
    const centered = x === 0 && y === 0 && k === 1;
    const left = -(centered ? window.innerWidth / 2 : x) / k;
    const top = -(centered ? window.innerHeight / 2 : y) / k;
    const view = { left, top, right: left + window.innerWidth / k, bottom: top + window.innerHeight / k };
    const keys = new Set<string>();
    const session = projectId ? projectImageSession(projectId, signal) : undefined;
    const preparationSignal = session?.controller.signal || signal;
    for (const node of project.nodes) {
        const meta = node.metadata;
        if (node.type !== CanvasNodeType.Image || !meta?.storageKey?.startsWith("resource:") || meta.batchRootId || node.parentId || meta.imageLayer || meta.imageLayerGroup) continue;
        if (!intersectsCanvasBounds(canvasNodeBounds(node), view)) continue;
        keys.add(meta.storageKey);
        if (keys.size >= MAX_PREVIEW_IMAGES) break;
    }
    for (const key of keys) {
        void getResourceAccess(key, "display", "thumbnail")
            .then((access) => {
                // 首屏缩略图与前台脚本同等优先，仍共用图片下载和解码队列。
                if (preparationSignal && !preparationSignal.aborted && access.actualVariant === "thumbnail") return prepareCanvasImage(resolveResourceAccessURL(access.url), preparationSignal, undefined, "high");
            })
            .catch(() => undefined);
    }
}

export function preloadCanvasProject(id: string, signal: AbortSignal) {
    if (signal.aborted || !hasRemoteUserDataSyncSession()) return;
    projectImageSession(id, signal);
    const store = useCanvasStore.getState();
    if (!store.hydrated || store.getDraftProject(id)) return;
    const cached = store.openProject(id);
    if (cached) {
        warmCanvasImages(cached, signal, id);
        return;
    }
    // 和编辑器共用同一个同步任务。失败由编辑器正常重试，已完成的加载仍会按版本校验。
    let prepared = false;
    const prepare = (project: CanvasProject) => {
        if (prepared || signal.aborted) return;
        prepared = true;
        // 预览失败不能打断画布同步，节点挂载后仍会自行加载。
        try {
            warmCanvasImages(project, signal, id);
        } catch {
            prepared = false;
        }
    };
    void loadCanvasProjectForEditing(id, { onPreview: prepare, onLoad: prepare }).catch(() => undefined);
}
