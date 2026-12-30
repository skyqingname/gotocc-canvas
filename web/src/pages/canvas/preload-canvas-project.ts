import { intersectsCanvasBounds } from "@/lib/canvas/canvas-node-visibility";
import { canvasNodeBounds } from "@/lib/canvas/canvas-spatial-index";
import { workspacePath } from "@/lib/workspace-routes";
import { getResourceAccess, resolveResourceAccessURL } from "@/services/api/resources";
import { prepareCanvasImage } from "@/services/canvas-image-loader";
import { hasRemoteUserDataSyncSession, loadCanvasProjectForEditing } from "@/services/user-data-sync";
import { useCanvasStore, type CanvasProject } from "@/stores/canvas/use-canvas-store";
import { CanvasNodeType } from "@/types/canvas";

const MAX_PREVIEW_IMAGES = 16;

let opening: { id: string; controller: AbortController } | undefined;

export function canvasOpeningSignal(id: string) {
    if (opening?.id === id && !opening.controller.signal.aborted) return opening.controller.signal;
    opening?.controller.abort();
    opening = { id, controller: new AbortController() };
    return opening.controller.signal;
}

// 列表、路由占位和编辑器可能先卸载再交接，只有离开目标画布才取消。
export function releaseCanvasOpening(id: string) {
    if (opening?.id !== id || window.location.pathname.replace(/\/$/, "") === workspacePath(`/canvas/${encodeURIComponent(id)}`)) return;
    opening.controller.abort();
    opening = undefined;
}

// 未点击时只合并请求缩略图地址。确认进入后才借用节点的下载、解码队列，离开即释放。
export function warmCanvasImages(project: Pick<CanvasProject, "nodes" | "viewport">, signal?: AbortSignal) {
    const { x, y, k } = project.viewport ?? { x: 0, y: 0, k: 1 };
    const centered = x === 0 && y === 0 && k === 1;
    const left = -(centered ? window.innerWidth / 2 : x) / k;
    const top = -(centered ? window.innerHeight / 2 : y) / k;
    const view = { left, top, right: left + window.innerWidth / k, bottom: top + window.innerHeight / k };
    const keys = new Set<string>();
    for (const node of project.nodes) {
        const meta = node.metadata;
        if (node.type !== CanvasNodeType.Image || !meta?.storageKey?.startsWith("resource:") || meta.batchRootId || node.parentId || meta.imageLayer || meta.imageLayerGroup) continue;
        if (!intersectsCanvasBounds(canvasNodeBounds(node), view)) continue;
        keys.add(meta.storageKey);
        if (keys.size >= MAX_PREVIEW_IMAGES) break;
    }
    return Promise.allSettled(
        Array.from(keys, async (key) => {
            const access = await getResourceAccess(key, "display", "thumbnail");
            // 首屏缩略图与前台脚本同等优先，仍共用图片下载和解码队列。
            if (signal && !signal.aborted && access.actualVariant === "thumbnail") await prepareCanvasImage(resolveResourceAccessURL(access.url), signal, undefined, "high");
        }),
    );
}

export function preloadCanvasProject(id: string, signal: AbortSignal) {
    if (signal.aborted || !hasRemoteUserDataSyncSession()) return;
    const store = useCanvasStore.getState();
    if (!store.hydrated || store.getDraftProject(id)) return;
    const cached = store.openProject(id);
    if (cached) {
        warmCanvasImages(cached, signal);
        return;
    }
    // 和编辑器共用同一个同步任务。失败由编辑器正常重试，已完成的加载仍会按版本校验。
    let prepared = false;
    const prepare = (project: CanvasProject) => {
        if (prepared || signal.aborted) return;
        prepared = true;
        // 预览失败不能打断画布同步，节点挂载后仍会自行加载。
        try {
            warmCanvasImages(project, signal);
        } catch {
            prepared = false;
        }
    };
    void loadCanvasProjectForEditing(id, { onPreview: prepare, onLoad: prepare }).catch(() => undefined);
}
