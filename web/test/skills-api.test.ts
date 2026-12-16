import { afterEach, beforeEach, expect, test } from "bun:test";

import { apiClient } from "@/services/api/request";
import { addSkill, getSealedSkillSessionFee, listAddedSkills } from "@/services/api/skills";
import { workspaceApiPath } from "@/lib/workspace-routes";

test("sealed skill fee quote follows the conversation and paying workspace", async () => {
    const original = apiClient.request;
    const requests: unknown[] = [];
    apiClient.request = (async (config) => {
        requests.push([config.url, config.params]);
        return { data: { code: 0, data: { status: "settled", feeMicrocredits: 0 }, msg: "ok" }, status: 200, headers: {} };
    }) as typeof apiClient.request;
    try {
        await expect(getSealedSkillSessionFee("a", "conv", "team")).resolves.toEqual({ status: "settled", feeMicrocredits: 0 });
        expect(requests).toEqual([["/skills/a/session-fee", { conversationId: "conv", teamId: "team" }]]);
        expect(workspaceApiPath("/skills/sealed", "team")).toBe("/skills/sealed");
        expect(workspaceApiPath("/skills/a/session-fee", "team")).toBe("/skills/a/session-fee");
        expect(() => workspaceApiPath("/skills/a/files", "team")).toThrow();
        expect(() => workspaceApiPath("/skills/a/session-fee", "team", "post")).toThrow();
    } finally {
        apiClient.request = original;
    }
});

test("added Skills retries a transient backend proxy failure", async () => {
    const original = apiClient.request;
    let attempts = 0;
    apiClient.request = (async () => {
        attempts += 1;
        if (attempts === 1) {
            throw {
                isAxiosError: true,
                message: "Request failed with status code 502",
                response: { status: 502, data: "Bad Gateway", headers: {} },
            };
        }
        return { data: { code: 0, data: { skills: [] }, msg: "ok" }, status: 200, headers: {} };
    }) as typeof apiClient.request;

    try {
        await expect(listAddedSkills()).resolves.toEqual({ skills: [] });
        expect(attempts).toBe(2);
    } finally {
        apiClient.request = original;
    }
});

test("a pending skills response cannot replace the cache after installation", async () => {
    const original = apiClient.request;
    let resolveStale: ((value: unknown) => void) | undefined;
    const staleResponse = new Promise((resolve) => {
        resolveStale = resolve;
    });
    let reads = 0;
    const envelope = (skills: unknown[]) => ({ data: { code: 0, data: { skills }, msg: "ok" }, status: 200, headers: {} });
    apiClient.request = (async (config) => {
        if (config.method === "post") return envelope([]);
        reads += 1;
        return reads === 1 ? staleResponse : envelope([{ skillId: "preset", isAdded: true }]);
    }) as typeof apiClient.request;

    try {
        await addSkill("preset"); // Invalidate a cache left by another reader.
        const pending = listAddedSkills();
        await addSkill("preset");
        const fresh = await listAddedSkills();
        resolveStale?.(envelope([]));
        await pending;
        expect(fresh.skills).toEqual([{ skillId: "preset", isAdded: true }]);
        expect((await listAddedSkills()).skills).toEqual(fresh.skills);
        expect(reads).toBe(2);
    } finally {
        resolveStale?.(envelope([]));
        apiClient.request = original;
    }
});

import { useUserStore } from "@/stores/use-user-store";
const skillUser = { id: "skill-user", username: "member", displayName: "Member", role: "user" as const, status: "active" as const };
beforeEach(() => useUserStore.setState({ user: skillUser, hydrated: true }));
afterEach(() => useUserStore.setState({ user: null, hydrated: false }));
