import { apiBaseURL, compactApiParams, http } from "@/services/api/request";

/** 技能分成月度汇总的一行：按技能聚合当月结算成功的调用。 */
export type SkillUsageSummaryItem = {
    skillId: string;
    skillName: string;
    sharePartner: string;
    shareBasisPoints: number;
    calls: number;
    feeMicrocredits: number;
    shareMicrocredits: number;
};

export type SkillUsageSummary = {
    month: string;
    items: SkillUsageSummaryItem[];
    totals: { calls: number; feeMicrocredits: number; shareMicrocredits: number };
};

/** 技能费结算成功时写入的一条使用流水；分成方和比例是结算时的快照。 */
export type SkillUsageRecord = {
    id: string;
    skillId: string;
    skillName: string;
    skillVersionId: string;
    userId: string;
    userAccount: string;
    taskId: string;
    billingOrderId: string;
    logicalModelId: string;
    modelCode: string;
    source: "web" | "cli";
    feeMicrocredits: number;
    sharePartner: string;
    shareBasisPoints: number;
    shareMicrocredits: number;
    createdAt: string;
};

export type SkillUsageRecordParams = {
    month: string;
    skillId?: string;
    page: number;
    pageSize: number;
};

export function getSkillUsageSummary(month: string, signal?: AbortSignal) {
    return http.get<SkillUsageSummary>("/admin/skill-usage/summary", { params: { month }, signal });
}

export function listSkillUsageRecords(params: SkillUsageRecordParams, signal?: AbortSignal) {
    return http.get<{ items: SkillUsageRecord[]; total: number }>("/admin/skill-usage/records", { params: compactApiParams(params), signal });
}

/** CSV 由后端直接生成（UTF-8 带 BOM），浏览器带登录 Cookie 直接下载。 */
export function skillUsageExportURL(month: string) {
    const base = String(apiBaseURL).replace(/\/$/, "");
    return `${base}/admin/skill-usage/export?month=${encodeURIComponent(month)}`;
}
