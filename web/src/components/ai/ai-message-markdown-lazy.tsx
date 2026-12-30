import { lazy, Suspense } from "react";
import type { AIMessageMarkdownProps } from "./ai-message-markdown";

const LazyAIMessageMarkdown = lazy(() => import("./ai-message-markdown").then((module) => ({ default: module.AIMessageMarkdown })));

export function AIMessageMarkdown(props: AIMessageMarkdownProps) {
    return (
        <Suspense fallback={<span className={props.className}>{props.children}</span>}>
            <LazyAIMessageMarkdown {...props} />
        </Suspense>
    );
}
