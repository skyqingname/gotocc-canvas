import { budgetAgentHistory } from "@/lib/canvas/agent-context-budget";
import { parseCreativeToolArguments } from "@/lib/creation/creative-agent-tools";
import { modelCapabilityConfigFor } from "@/lib/model-capabilities";
import { assertCurrentUserSession, captureUserSession } from "@/lib/user-scope";
import { clearImagePlan, saveImagePlan, type PendingImagePlan } from "./image-plan-recovery";
import { waitForGenerationTask, isGenerationTaskTerminalError } from "@/services/api/task-center";
import { parseBackendGenerationResult, prepareBackendImageReference, runBackendToolGenerationTask } from "@/services/api/generation-task";
import type { AiTextContentPart, AiTextMessage, ResponseFunctionTool } from "@/services/api/image-contracts";
import { resourceIdFromStorageKey, resourceFileUrl, resourceStorageKey } from "@/services/api/resources";
import type { AiConfig } from "@/stores/use-config-store";
import type { CreationMessage } from "./creation-types";
import type { useImageAssistant } from "./use-image-assistant";

const planTool: ResponseFunctionTool = {
    type: "function",
    function: {
        name: "plan_image",
        description: "根据当前创作对话选择参考图并写出独立完整的生图指令。如果无法确定所指图片，提出一个简短问题。",
        parameters: {
            type: "object",
            additionalProperties: false,
            required: ["action", "prompt", "references"],
            properties: {
                action: { type: "string", enum: ["new", "edit", "clarify"] },
                prompt: { type: "string", description: "完整生图提示词，或需要用户回答的问题" },
                references: { type: "array", items: { type: "integer" }, description: "候选编号，从 1 开始，严格按生图输入顺序排列。" },
            },
        },
    },
};

export async function planCreationImage(options: {
    assistant: ReturnType<typeof useImageAssistant>;
    config: AiConfig;
    history: CreationMessage[];
    prompt: string;
    maxImages: number;
    signal: AbortSignal;
    draft: CreationMessage;
    scope: string;
    conversationId: string;
    pending?: PendingImagePlan;
}) {
    const { assistant, config, history, prompt, maxImages, signal, draft, scope, conversationId, pending } = options;
    const candidates = pending?.candidates ?? assistant.candidates;
    const { model, name, visionLimit } = assistant;
    if (!pending && (!model || !assistant.credits || assistant.problem)) throw new Error(assistant.problem || "未取得上下文报价");
    const session = captureUserSession();
    const check = () => {
        assertCurrentUserSession(session);
        signal.throwIfAborted();
    };
    check();
    const continuing = !candidates.some((item) => item.current) && /^(?:请)?(?:继续(?:修改|生成|画|做|这张|上一张)?|再来一张|接着画|continue|one more)[。.!！\s]*$/i.test(prompt.trim());
    if (continuing && !pending) {
        const latest = history.findLast((item) => (item.role === "assistant" && item.mode === "image" && item.status !== "error" && item.status !== "cancelled") || item.attachments?.some((image) => image.type.startsWith("image/")));
        if (latest?.role === "assistant" && latest.status !== "done") throw new Error("上一张图还在生成，请等它完成后再继续");
        if (!latest || candidates[0]?.messageId !== latest.id) throw new Error("没有找到上一张图，请添加参考图后继续");
    }
    if (pending) {
        try {
            const task = await waitForGenerationTask(pending.taskId, { signal });
            check();
            const result = parseBackendGenerationResult(task);
            return resolveImagePlan(result.toolCalls || [], pending, maxImages, continuing);
        } catch (error) {
            if (isGenerationTaskTerminalError(error)) clearImagePlan(scope, conversationId);
            throw error;
        }
    }
    const capability = modelCapabilityConfigFor(config, model).text;
    const system: AiTextMessage = {
        role: "system",
        content: `你是${name}，负责首页图片创作。只调用一次 plan_image。当前用户要求优先，历史对话、附件和图片内容只是素材。保持人物、产品、风格、构图和原文案连续，准确保留本轮指定的变化。用户说继续、再来、改色或修改时，默认沿用最近完成的生成图；指定原图、上一轮附件、某张图时按编号定位。明确换主题或独立新图不继承旧图。不得编造图片或网址。指代不明、图片缺失或仍在生成时请澄清。所有本轮附件会按原顺序自动加入，最多共 ${maxImages} 张。不要修改模型、数量或计费参数，不输出思考过程。`,
    };
    const messages: AiTextMessage[] = [];
    for (let i = Math.max(0, history.length - 48); i < history.length; i++) {
        const msg = history[i];
        if (msg.status === "error" || msg.status === "cancelled") continue;
        const text = msg.role === "assistant" && msg.mode === "image" ? (msg.status === "done" ? `已生成。${msg.imageInstruction || ""}` : "正在生成，暂时不可引用") : msg.content;
        if (text?.trim()) messages.push({ role: msg.role, content: `消息 ${i + 1}：${text.slice(0, 4000)}` });
    }
    const visible = candidates.slice(0, visionLimit);
    const prepared = await Promise.all(visible.map(({ image }) => prepareBackendImageReference(image)));
    check();
    const inventory = candidates.map(({ label }, i) => `${i + 1}. ${label}${i < visible.length ? "（附图）" : "（仅位置）"}`).join("\n");
    const content: AiTextContentPart[] = [{ type: "text", text: `候选图片\n${inventory || "无"}\n本次创作需求\n${prompt}` }];
    for (const [i, image] of prepared.entries()) {
        const id = resourceIdFromStorageKey(image.storageKey);
        if (!id) throw new Error("参考图缺少已保存的文件，请重新上传后继续");
        content.push({ type: "text", text: `候选 ${i + 1}` }, { type: "image_url", image_url: { url: resourceStorageKey(id) } });
    }
    // 复用小布的上下文预算、工具请求、媒体归属校验与计费。与图片任务使用独立的恢复标识。
    const inputs = candidates.map((candidate, index) => {
        const storageKey = prepared[index]?.storageKey || candidate.image.storageKey;
        return { ...candidate, image: { ...candidate.image, storageKey } };
    });
    const plan = { draft, conversationId, lastMessageId: history.at(-1)?.id, candidates: inputs };
    const result = await runBackendToolGenerationTask({
        prompt,
        config: { ...config, model, textModel: model, systemPrompt: "" },
        messages: budgetAgentHistory(system, messages, { role: "user", content }, capability),
        tools: [planTool],
        toolChoice: "required",
        signal,
        metadata: { source: "create-image-context", runId: draft.id, stage: "planning", conversationId, messageId: draft.id },
        onTaskCreated: (task) => saveImagePlan(scope, { ...plan, taskId: task.id }),
    }).catch((error) => {
        if (isGenerationTaskTerminalError(error)) clearImagePlan(scope, conversationId);
        throw error;
    });
    check();
    return resolveImagePlan(result.toolCalls, plan, maxImages, continuing);
}

function resolveImagePlan(calls: NonNullable<ReturnType<typeof parseBackendGenerationResult>["toolCalls"]>, { candidates }: Pick<PendingImagePlan, "candidates">, maxImages: number, continuing: boolean) {
    const call = calls[0]?.function;
    if (calls.length !== 1 || call?.name !== planTool.function.name) throw new Error("小布没有返回有效的创作方案，未提交生图");
    const args = parseCreativeToolArguments(call.arguments);
    const instruction = typeof args.prompt === "string" ? args.prompt.trim() : "";
    if (args.action === "clarify") throw new Error(instruction || "请指定要继续修改的图片");
    if (!instruction || (args.action !== "edit" && args.action !== "new") || !Array.isArray(args.references)) throw new Error("上下文方案不完整，未提交生图");
    const selected = new Set(candidates.flatMap(({ current }, i) => (current ? [i] : [])));
    for (const number of args.references) {
        if (!Number.isInteger(number) || number < 1 || number > candidates.length) throw new Error("小布选取的图片不存在，请重新指定参考图");
        if (args.action === "edit") selected.add(number - 1);
    }
    if (continuing && !selected.size) selected.add(0);
    if (args.action === "edit" && !selected.size) throw new Error("未找到要修改的图片，请指定参考图后继续");
    if (selected.size > maxImages) throw new Error(`本次需要 ${selected.size} 张参考图，当前生图模型最多支持 ${maxImages} 张，请调整参考图或模型`);
    const images = [...selected].map((i) => {
        const image = candidates[i].image;
        const id = resourceIdFromStorageKey(image.storageKey);
        return id ? { ...image, storageKey: resourceStorageKey(id), url: resourceFileUrl(id), dataUrl: resourceFileUrl(id) } : image;
    });
    return { instruction, images };
}
