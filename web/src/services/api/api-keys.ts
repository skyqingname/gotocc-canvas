import { http } from "@/services/api/request";

/** 画布 CLI 用的个人 API 密钥：明文保存，用户随时可以再次复制。 */
export type UserApiKey = {
    id: string;
    name: string;
    key: string;
    lastUsedAt: string | null;
    createdAt: string;
};

export function listApiKeys(signal?: AbortSignal) {
    return http.get<UserApiKey[]>("/api-keys", { signal });
}

export function createApiKey(name: string) {
    return http.post<UserApiKey>("/api-keys", { name });
}

export function deleteApiKey(id: string) {
    return http.delete<unknown>(`/api-keys/${encodeURIComponent(id)}`);
}
