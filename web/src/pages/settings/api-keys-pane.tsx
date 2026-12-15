import { useQuery } from "@tanstack/react-query";
import { App, Button, Input, Popconfirm, Table, Typography } from "antd";
import { Plus, Trash2 } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { TableSurface } from "@/components/layout/workspace-page";
import { WorkspaceErrorState } from "@/components/layout/workspace-state";
import { currentLocale } from "@/i18n";
import { createApiKey, deleteApiKey, listApiKeys, type UserApiKey } from "@/services/api/api-keys";
import { useUserStore } from "@/stores/use-user-store";

/** CLI 由画布站自己提供下载，文件名按 huabu-<系统>-<架构>。 */
const CLI_DOWNLOADS = [
    { key: "darwinArm64", file: "huabu-darwin-arm64" },
    { key: "darwinAmd64", file: "huabu-darwin-amd64" },
    { key: "windowsAmd64", file: "huabu-windows-amd64.exe" },
    { key: "linuxAmd64", file: "huabu-linux-amd64" },
    { key: "linuxArm64", file: "huabu-linux-arm64" },
] as const;

function formatTime(value: string) {
    return new Date(value).toLocaleString(currentLocale());
}

/** 设置页「API 密钥」：管理画布 CLI 的个人密钥，并给出 CLI 下载与本地 Agent 的用法。 */
export function ApiKeysPane() {
    const { t } = useTranslation();
    const { message } = App.useApp();
    const userId = useUserStore((state) => state.user?.id);
    const keys = useQuery({ queryKey: ["api-keys", userId], queryFn: ({ signal }) => listApiKeys(signal) });
    const [name, setName] = useState("");
    const [creating, setCreating] = useState(false);
    const usage = t("account.settings.apiKeys.usage", { site: window.location.origin });

    const create = async () => {
        setCreating(true);
        try {
            await createApiKey(name.trim());
            setName("");
            message.success(t("account.settings.apiKeys.created"));
            await keys.refetch();
        } catch (error) {
            message.error(error instanceof Error ? error.message : t("account.settings.apiKeys.createFailed"));
        } finally {
            setCreating(false);
        }
    };

    const remove = async (key: UserApiKey) => {
        try {
            await deleteApiKey(key.id);
            message.success(t("account.settings.apiKeys.deleted"));
            await keys.refetch();
        } catch (error) {
            message.error(error instanceof Error ? error.message : t("account.settings.apiKeys.deleteFailed"));
        }
    };

    return (
        <div className="flex flex-col gap-6">
            <section>
                <div className="flex flex-wrap items-center gap-2">
                    <Input
                        className="max-w-xs"
                        value={name}
                        maxLength={80}
                        placeholder={t("account.settings.apiKeys.namePlaceholder")}
                        aria-label={t("account.settings.apiKeys.name")}
                        onChange={(event) => setName(event.target.value)}
                        onPressEnter={() => {
                            if (name.trim() && !creating) void create();
                        }}
                    />
                    <Button type="primary" icon={<Plus className="size-4" />} loading={creating} disabled={!name.trim()} onClick={() => void create()}>
                        {t("account.settings.apiKeys.create")}
                    </Button>
                </div>
                {keys.isError ? (
                    <WorkspaceErrorState compact title={t("account.settings.apiKeys.loadFailed")} description={keys.error.message} onRetry={() => void keys.refetch()} />
                ) : (
                    <TableSurface>
                        <Table<UserApiKey>
                            rowKey="id"
                            size="small"
                            loading={keys.isPending}
                            dataSource={keys.data}
                            pagination={false}
                            scroll={{ x: 760 }}
                            locale={{ emptyText: t("account.settings.apiKeys.empty") }}
                            columns={[
                                { key: "name", title: t("account.settings.apiKeys.name"), width: 160, render: (_, key) => <span className="font-medium">{key.name}</span> },
                                {
                                    key: "key",
                                    title: t("account.settings.apiKeys.key"),
                                    render: (_, key) => (
                                        <Typography.Text className="font-mono text-xs" copyable={{ text: key.key, tooltips: [t("account.settings.apiKeys.copy"), t("account.settings.apiKeys.copied")] }}>
                                            {key.key}
                                        </Typography.Text>
                                    ),
                                },
                                { key: "createdAt", title: t("account.settings.apiKeys.createdAt"), width: 170, render: (_, key) => formatTime(key.createdAt) },
                                { key: "lastUsedAt", title: t("account.settings.apiKeys.lastUsedAt"), width: 170, render: (_, key) => (key.lastUsedAt ? formatTime(key.lastUsedAt) : t("account.settings.apiKeys.neverUsed")) },
                                {
                                    key: "actions",
                                    title: t("account.settings.apiKeys.actions"),
                                    width: 90,
                                    align: "right",
                                    render: (_, key) => (
                                        <Popconfirm
                                            title={t("account.settings.apiKeys.deleteTitle", { name: key.name })}
                                            description={t("account.settings.apiKeys.deleteContent")}
                                            okText={t("common.delete")}
                                            okButtonProps={{ danger: true }}
                                            cancelText={t("common.cancel")}
                                            onConfirm={() => remove(key)}
                                        >
                                            <Button type="text" danger size="small" icon={<Trash2 className="size-3.5" />}>
                                                {t("account.settings.apiKeys.delete")}
                                            </Button>
                                        </Popconfirm>
                                    ),
                                },
                            ]}
                        />
                    </TableSurface>
                )}
            </section>

            <section>
                <h3 className="text-sm font-medium text-foreground">{t("account.settings.apiKeys.cliTitle")}</h3>
                <p className="mt-1 text-[var(--fs-caption)] text-muted-foreground">{t("account.settings.apiKeys.cliDescription")}</p>
                <div className="mt-2 flex flex-wrap gap-x-4 gap-y-1 text-sm">
                    {CLI_DOWNLOADS.map((item) => (
                        <a key={item.key} className="text-foreground underline underline-offset-2" href={`/downloads/huabu/${item.file}`} download={item.file}>
                            {t(`account.settings.apiKeys.platforms.${item.key}`)}
                        </a>
                    ))}
                </div>
            </section>

            <section>
                <div className="flex items-center justify-between gap-2">
                    <h3 className="text-sm font-medium text-foreground">{t("account.settings.apiKeys.usageTitle")}</h3>
                    <Typography.Text copyable={{ text: usage, tooltips: [t("account.settings.apiKeys.copyUsage"), t("account.settings.apiKeys.copied")] }} />
                </div>
                <pre className="thin-scrollbar mt-2 overflow-x-auto rounded-xl bg-surface-secondary/80 px-4 py-3 font-mono text-xs leading-5 text-foreground/85">{usage}</pre>
            </section>

            <section>
                <h3 className="text-sm font-medium text-foreground">{t("account.settings.apiKeys.agentTitle")}</h3>
                <p className="mt-1 text-[var(--fs-caption)] leading-5 text-muted-foreground">{t("account.settings.apiKeys.agentDescription")}</p>
            </section>
        </div>
    );
}
