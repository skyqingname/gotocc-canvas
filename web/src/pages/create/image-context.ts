import { resourceFileUrl, resourceIdFromFileUrl, resourceIdFromStorageKey, resourceStorageKey } from "@/services/api/resources";
import { splitCreationAttachments, type CreationAttachment } from "./creation-assets";
import type { CreationMessage } from "./creation-types";
import type { ReferenceImage } from "@/types/image";

type Candidate = { image: ReferenceImage; label: string; current: boolean; messageId?: string };

// 只使用当前会话真正保存的文件。签名 URL 会过期，不能用模型返回的 URL 替代它。
export function imageContextCandidates(messages: CreationMessage[], attachments: CreationAttachment[]) {
    const pool: Candidate[] = [];
    const seen = new Set<string>();
    const add = (image: ReferenceImage, label: string, messageId?: string) => {
        const current = messageId === undefined;
        const id = resourceIdFromStorageKey(image.storageKey) || resourceIdFromFileUrl(image.url) || resourceIdFromFileUrl(image.dataUrl);
        const key = id ? resourceStorageKey(id) : image.storageKey || image.id;
        if (!key || seen.has(key) || (!id && !current && !image.storageKey?.startsWith("image:"))) return;
        seen.add(key);
        pool.push({ image: id ? { ...image, storageKey: resourceStorageKey(id), dataUrl: resourceFileUrl(id), url: resourceFileUrl(id) } : image, label, current, messageId });
    };
    splitCreationAttachments(attachments).referenceImages.forEach((image, index) => add(image, `本轮附件 ${index + 1}`));
    // 优先最近成片和上一轮用户原图，同一批保持原顺序。只把有界候选集交给助手。
    for (let i = messages.length - 1; i >= 0 && pool.length < 24; i--) {
        const msg = messages[i];
        if (msg.role === "user") {
            splitCreationAttachments(msg.attachments || []).referenceImages.forEach((image, index) => add(image, `消息 ${i + 1} 的参考图 ${index + 1}`, msg.id));
        } else if (msg.mode === "image" && msg.status === "done") {
            const keys = msg.resultStorageKeys || [];
            const urls = msg.resultUrls || [];
            for (let j = 0; j < Math.max(keys.length, urls.length); j++) {
                const label = `消息 ${i + 1} 的生成图 ${j + 1}`;
                add({ id: `${msg.id}-${j}`, name: label, type: "image/png", storageKey: keys[j], dataUrl: urls[j] || "" }, label, msg.id);
            }
        }
    }
    return pool.slice(0, Math.max(24, attachments.length));
}
