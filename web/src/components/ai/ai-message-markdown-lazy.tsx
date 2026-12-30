import { preloadableLazy } from "@/lib/preloadable-lazy";
import type { AIMessageMarkdownProps } from "./ai-message-markdown";

export const AIMessageMarkdown = preloadableLazy<AIMessageMarkdownProps>(() => import("./ai-message-markdown").then((module) => ({ default: module.AIMessageMarkdown })), {
    fallback: ({ className, children }) => <span className={className}>{children}</span>,
});
