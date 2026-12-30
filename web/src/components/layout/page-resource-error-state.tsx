import { App, Button } from "antd";
import { Component, useEffect, useId, type ReactNode } from "react";

import { WorkspaceState } from "@/components/layout/workspace-state";
import { reloadAfterChunkFailure } from "@/lib/chunk-recovery";
import { PageResourceError } from "@/lib/module-preload";

export function PageResourceErrorState({ error, onRetry }: { error: PageResourceError; onRetry?: () => void }) {
    const missing = error.status === 404 || error.status === 410;
    const offline = typeof navigator !== "undefined" && !navigator.onLine;
    return (
        <WorkspaceState
            kind="error"
            icon="error"
            title={offline ? "网络连接中断" : "页面资源加载失败"}
            description={missing ? "页面文件已找不到。可以重试，或保存手头的内容后重新加载页面。" : offline ? "连接恢复后，请重试。" : error.message}
            action={onRetry ? <Button onClick={onRetry}>重试</Button> : undefined}
            secondaryAction={missing || !onRetry ? <Button onClick={reloadAfterChunkFailure}>重新加载页面</Button> : undefined}
        />
    );
}

// 浮层没有可用的行内布局，重试入口需要出现在画布和工具栏之上。
function OverlayResourceError({ label, onRetry }: { label: string; onRetry: () => void }) {
    const { message } = App.useApp();
    const key = useId();
    useEffect(() => {
        void message.error({
            key,
            duration: 0,
            content: (
                <>
                    {label}加载失败
                    <Button type="link" size="small" onClick={onRetry}>
                        重试
                    </Button>
                </>
            ),
        });
        return () => message.destroy(key);
    }, [key, label, message, onRetry]);
    return null;
}

export class PageResourceBoundary extends Component<{ children: ReactNode; onRetry: () => void; retryLabel?: string }, { failure: { error: unknown } | null }> {
    state: { failure: { error: unknown } | null } = { failure: null };

    static getDerivedStateFromError(error: unknown) {
        return { failure: { error } };
    }

    retry = () => {
        this.props.onRetry();
        this.setState({ failure: null });
    };

    render() {
        const { failure } = this.state;
        if (!failure) return this.props.children;
        if (!(failure.error instanceof PageResourceError)) throw failure.error;
        if (this.props.retryLabel) return <OverlayResourceError label={this.props.retryLabel} onRetry={this.retry} />;
        return <PageResourceErrorState error={failure.error} onRetry={this.retry} />;
    }
}
