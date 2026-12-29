import { useMemo } from "react";
import { useQuery } from "@tanstack/react-query";
import { modelCapabilityConfigFor } from "@/lib/model-capabilities";
import { systemModelQuoteRequest } from "@/lib/model-pricing";
import { getActiveUserScope } from "@/lib/user-scope";
import { workspaceTeamId } from "@/lib/workspace-routes";
import { quoteModel } from "@/services/api/logical-models";
import { modelDisplayName, modelOptionName, resolveModelChannel, selectableModelsByCapability, type AiConfig } from "@/stores/use-config-store";
import { useAppearanceStore } from "@/stores/use-appearance-store";
import { useUserStore } from "@/stores/use-user-store";
import { imageContextCandidates } from "./image-context";
import type { CreationAttachment } from "./creation-assets";
import type { CreationMessage } from "./creation-types";

function systemLuna(config: AiConfig) {
    const models = selectableModelsByCapability(config, "text").filter((option) => resolveModelChannel(config, option).scope === "system");
    // 系统渠道有时只公开 MODEL 编号和展示名。执行时仍使用目录给出的完整路由值。
    return models.find((value) => modelOptionName(value).toLowerCase() === "gpt-6-luna") || models.find((value) => /^gpt[ -]?6[ -]?luna$/i.test(modelDisplayName(config, value))) || "";
}

export function useImageAssistant(config: AiConfig, enabled: boolean, messages: CreationMessage[] | undefined, attachments: CreationAttachment[]) {
    const userId = useUserStore((s) => s.user?.id);
    const billing = useUserStore((s) => s.features.creditsEnabled);
    const name = useAppearanceStore((s) => s.appearance.canvas?.agentName?.trim() || "小布");
    const model = useMemo(() => (enabled ? systemLuna(config) : ""), [config, enabled]);
    const candidates = useMemo(() => (enabled ? imageContextCandidates(messages || [], attachments) : []), [enabled, messages, attachments]);
    // 按目录能力限制实际读图开销。更早的图片仍可按消息编号选取，不整段重复传图。
    const visionLimit = model ? Math.min(6, modelCapabilityConfigFor(config, model).text?.references.maxImages || 0) : 0;
    const imageCount = Math.min(visionLimit, candidates.length);
    const request = useMemo(() => (model ? systemModelQuoteRequest(config, model, "text", { input: { textCount: 1, imageCount, videoCount: 0, audioCount: 0, characterCount: 0 } }) : undefined), [config, model, imageCount]);
    const quote = useQuery({
        queryKey: ["creation-image-context-quote", getActiveUserScope(), userId, request],
        enabled: Boolean(enabled && userId && billing && !workspaceTeamId && request),
        queryFn: ({ signal }) => quoteModel(request!, signal).then(({ quote }) => quote),
        staleTime: 30_000,
        retry: 1,
    });
    const amount = quote.data?.amountMicrocredits;
    const problem =
        !enabled || !userId
            ? ""
            : workspaceTeamId
              ? "团队空间暂不支持生图"
              : !billing || !request
                ? "请先启用计费的 GPT-6 Luna 系统文本模型"
                : quote.isPending
                  ? "正在获取上下文报价"
                  : quote.isError || !amount || !Number.isSafeInteger(amount) || amount < 0
                    ? "GPT-6 Luna 计费报价不可用，请刷新后重试"
                    : "";
    return { name, model, candidates, visionLimit, problem, credits: !problem && amount ? amount / 1_000_000 : undefined };
}
