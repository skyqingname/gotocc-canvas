import { useUserStore } from "@/stores/use-user-store";
import { useEffect, useMemo } from "react";
import { useInfiniteQuery, useQuery, useQueryClient, type InfiniteData } from "@tanstack/react-query";

import { listGenerationTaskPage, type GenerationTask, type GenerationTaskPage } from "@/services/api/task-center";
import { subscribeGenerationTaskSuccess } from "@/services/generation-completion-tracker";
import { getActiveUserScope } from "@/lib/user-scope";
import { unlinkedCanvasVideos } from "@/lib/canvas/canvas-video-recovery";
import type { CanvasNodeData } from "@/types/canvas";

type TaskView = "active" | "history" | "videos";

// 首页可能因新任务插入而超过 30 项。只有首页之外还有未完成任务时才需要重查旧页。
function hasUnfinishedOlderTasks(pages: GenerationTaskPage[]) {
    return pages.some((page, index) => page.tasks.some((task, row) => (index > 0 || row >= 30) && (task.status === "queued" || task.status === "running")));
}

export function canvasWorkspaceTasksKey(userId: string | undefined, projectId: string, view: TaskView) {
    return ["canvas-workspace-tasks", getActiveUserScope(), userId, projectId, view] as const;
}

/** 新建任务先放到列表顶部（同 id 去重），refetch 返回前面板就能看到它。 */
export function insertCreatedWorkspaceTask(previous: GenerationTask[] | undefined, task: GenerationTask): GenerationTask[] {
    return [task, ...(previous || []).filter((item) => item.id !== task.id)];
}

export function useCanvasWorkspaceTasks(projectId: string, enabled: boolean, view: TaskView) {
    const userId = useUserStore((s) => s.user?.id);
    const queryClient = useQueryClient();
    const query = useInfiniteQuery({
        queryKey: canvasWorkspaceTasksKey(userId, projectId, view),
        initialPageParam: undefined as string | undefined,
        queryFn: ({ pageParam, signal }) => listGenerationTaskPage({ limit: view === "videos" ? 100 : 30, projectId, activeOnly: view === "active", videoResultsOnly: view === "videos", cursor: pageParam }, signal),
        getNextPageParam: (page) => page.nextCursor,
        enabled: enabled && Boolean(projectId) && Boolean(userId),
        // 短时间内重新打开也要查到离开期间完成的视频，不沿用旧的空列表。
        ...(view === "videos" ? { staleTime: 0 } : {}),
        refetchInterval: (current) => {
            const pages = current.state.data?.pages;
            if (view === "videos") return false;
            if (pages && pages.length > 1) return hasUnfinishedOlderTasks(pages) ? 10_000 : false;
            const data = pages?.[0]?.tasks;
            if (!data?.length) return 10_000;
            const hasActive = data.some((task) => (task.status === "queued" || task.status === "running") && !isInternalAgentTask(task));
            return hasActive ? 3_000 : 10_000;
        },
        refetchOnWindowFocus: (current) => {
            const pages = current.state.data?.pages;
            return !pages || pages.length < 2 || (view === "history" && hasUnfinishedOlderTasks(pages));
        },
    });

    // 历史页都已结束时只轮询首页，避免每次重放全部游标请求。
    const pagedHistory = enabled && view === "history" && Boolean(query.data && query.data.pages.length > 1 && !hasUnfinishedOlderTasks(query.data.pages));
    const head = useQuery({
        queryKey: [...canvasWorkspaceTasksKey(userId, projectId, view), "latest"],
        queryFn: ({ signal }) => listGenerationTaskPage({ limit: 30, projectId, activeOnly: false }, signal),
        enabled: pagedHistory,
        refetchInterval: 10_000,
        gcTime: 0,
    });
    useEffect(() => {
        const latest = head.data;
        if (!pagedHistory || !latest || head.isFetching || head.isError || query.isFetching) return;
        queryClient.setQueryData<InfiniteData<GenerationTaskPage>>(canvasWorkspaceTasksKey(userId, projectId, view), (previous) => {
            if (!previous || previous.pages.length < 2) return previous;
            const [first, ...older] = previous.pages;
            const tasks = new Map(first.tasks.map((task) => [task.id, task]));
            // 首页已被新任务完全替换时，旧游标不能用于跨过中间缺失的记录。
            if (!latest.tasks.some((task) => tasks.has(task.id))) return { pages: [latest], pageParams: [undefined] };
            let changed = false;
            for (const task of latest.tasks) {
                const old = tasks.get(task.id);
                if (old && Date.parse(old.updatedAt) >= Date.parse(task.updatedAt) && old.status === task.status && old.providerRequestId === task.providerRequestId) continue;
                if (old && Date.parse(old.updatedAt) > Date.parse(task.updatedAt)) continue;
                tasks.set(task.id, task);
                changed = true;
            }
            if (!changed) return previous;
            const ordered = [...tasks.values()].sort((a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt) || b.id.localeCompare(a.id));
            return { ...previous, pages: [{ ...first, tasks: ordered }, ...older] };
        });
    }, [head.data, head.isFetching, head.isError, pagedHistory, projectId, query.isFetching, queryClient, userId, view]);

    useEffect(() => {
        if (!enabled || !userId || !projectId) return;
        if (view === "videos") {
            return subscribeGenerationTaskSuccess((task) => {
                if (task.projectId === projectId && task.type === "canvas_video") void query.refetch();
            });
        }
        const handleTaskCreated = (event: Event) => {
            const task = (event as CustomEvent<{ task?: GenerationTask }>).detail?.task;
            if (!task?.id || task.projectId !== projectId) return;
            queryClient.setQueryData<InfiniteData<GenerationTaskPage>>(canvasWorkspaceTasksKey(userId, projectId, view), (previous) => {
                if (!previous) return;
                const [first, ...rest] = previous.pages;
                return { ...previous, pages: [{ ...first, tasks: insertCreatedWorkspaceTask(first?.tasks, task) }, ...rest] };
            });
            void query.refetch();
        };
        const handleTaskCancelled = (event: Event) => {
            const task = (event as CustomEvent<{ task?: GenerationTask }>).detail?.task;
            if (task?.projectId === projectId) void query.refetch();
        };
        window.addEventListener("canvas:task-created", handleTaskCreated);
        window.addEventListener("canvas:task-cancelled", handleTaskCancelled);
        return () => {
            window.removeEventListener("canvas:task-created", handleTaskCreated);
            window.removeEventListener("canvas:task-cancelled", handleTaskCancelled);
        };
    }, [enabled, projectId, query.refetch, queryClient, userId, view]);

    // 任务面板隐藏 Agent 内部任务；历史面板消费全量 allTasks。
    const allTasks = useMemo(() => query.data?.pages.flatMap((page) => page.tasks) ?? [], [query.data]);
    const tasks = useMemo(() => allTasks.filter((task) => !isInternalAgentTask(task)), [allTasks]);

    return {
        tasks,
        allTasks,
        error: query.data ? null : query.error,
        refreshFailed: Boolean(query.data && query.error) || (pagedHistory && head.isError),
        hasMore: query.hasNextPage,
        fetchMore: query.fetchNextPage,
        loading: query.isLoading,
        refreshing: query.isFetching,
        /** 正在同步且还没有任何数据：消费方应显示加载态而不是空态 */
        syncing: query.isFetching && !query.data,
        refetch: query.refetch,
    };
}

export function useCanvasRecoveryVideos(projectId: string, nodes: CanvasNodeData[], enabled: boolean, browsing: boolean) {
    const query = useCanvasWorkspaceTasks(projectId, enabled, "videos");
    const { allTasks, hasMore, refreshing, refreshFailed, fetchMore } = query;
    const videos = useMemo(() => unlinkedCanvasVideos(projectId, nodes, allTasks), [projectId, nodes, allTasks]);
    // 画布快照可能只有旧任务，甚至连新节点也没有。已关联的整页不能作为没有遗漏的依据。
    useEffect(() => {
        if (enabled && browsing && !videos.size && hasMore && !refreshing && !refreshFailed) void fetchMore({ cancelRefetch: false });
    }, [enabled, browsing, videos.size, allTasks, hasMore, refreshing, refreshFailed, fetchMore]);
    return { ...query, videos };
}

function isInternalAgentTask(task: GenerationTask) {
    return task.operation?.startsWith("cloud_agent") === true;
}
