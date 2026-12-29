import { scopedStorageKey } from "@/lib/user-scope";
import { historyMessagePayload } from "@/services/creation-history-payload";
import { restoreHistoryMedia } from "@/services/creation-history-media";
import type { CreationMessage } from "./creation-types";
import type { imageContextCandidates } from "./image-context";

// A planning task is a paid text task, never an image result. Keep its numbered
// inputs stable across reloads even when other images finish in the meantime.
export type PendingImagePlan = {
    conversationId: string;
    taskId: string;
    draft: CreationMessage;
    lastMessageId?: string;
    candidates: ReturnType<typeof imageContextCandidates>;
};

// If the browser blocks session storage, continue observing the paid task in memory.
const volatilePlans = new Map<string, PendingImagePlan>();
const key = (scope: string) => scopedStorageKey("creation-image-plan-v1", scope);

export function saveImagePlan(scope: string, plan: PendingImagePlan) {
    const candidates = plan.candidates.map(({ image, ...candidate }) => ({
        ...candidate,
        image: { id: image.id, type: image.type, name: image.name, storageKey: image.storageKey, dataUrl: "" },
    }));
    // Never persist signed URLs, inline images or the provider configuration.
    try {
        sessionStorage.setItem(key(scope), JSON.stringify({ ...plan, draft: historyMessagePayload(plan.draft), candidates }));
        volatilePlans.delete(scope);
    } catch {
        volatilePlans.set(scope, plan);
    }
}

export function readImagePlan(scope: string): PendingImagePlan | undefined {
    if (volatilePlans.has(scope)) return volatilePlans.get(scope);
    try {
        const raw = sessionStorage.getItem(key(scope));
        if (!raw) return;
        const plan = JSON.parse(raw) as PendingImagePlan;
        if (!plan.taskId || !plan.conversationId || !plan.draft?.id || !Array.isArray(plan.candidates)) return;
        return { ...plan, draft: restoreHistoryMedia(plan.draft) };
    } catch {
        return;
    }
}

export function clearImagePlan(scope: string, conversationId: string) {
    if (readImagePlan(scope)?.conversationId !== conversationId) return;
    volatilePlans.delete(scope);
    try {
        sessionStorage.removeItem(key(scope));
    } catch {
        // Storage is disabled in this tab.
    }
}

export function matchingImagePlan(scope: string, conversationId: string, lastMessageId: string | undefined, prompt: string, attachments: CreationMessage["attachments"]) {
    const plan = readImagePlan(scope);
    if (!plan || plan.conversationId !== conversationId || plan.lastMessageId !== lastMessageId || plan.draft.content !== prompt.trim()) return;
    const keys = (images: CreationMessage["attachments"]) => JSON.stringify((images || []).map((item) => [item.id, item.storageKey]));
    return keys(plan.draft.attachments) === keys(attachments) ? plan : undefined;
}
