import type { Plugin } from "vite";

/** Keep the startup dependency graph together without pulling in lazy routes. */
export function startupChunks(): Plugin {
    const startupModules = new Set<string>();
    const entryModules = new Set<string>();
    const layoutModules = new Set<string>();
    const standaloneModules = new Set<string>();
    const editorUtilities = new Map<string, string>();
    return {
        name: "canvas-startup-chunks",
        apply: "build",
        buildEnd(error) {
            if (error) return;
            const editor = new Set<string>();
            const beforeEditor = new Set<string>();
            const consumers = {
                create: new Set<string>(),
                assets: new Set<string>(),
                share: new Set<string>(),
                agent: new Set<string>(),
            };
            const visit = (id: string, target: Set<string>) => {
                if (target.has(id)) return;
                target.add(id);
                const info = this.getModuleInfo(id);
                for (const dependency of info?.importedIds || []) visit(dependency, target);
            };
            for (const id of this.getModuleIds()) {
                const file = id.replaceAll("\\", "/");
                if (file.endsWith("/src/main.tsx")) visit(id, entryModules);
                if (file.endsWith("/src/application.tsx")) visit(id, startupModules);
                if (file.endsWith("/src/layouts/user-layout.tsx")) visit(id, layoutModules);
                if (file.endsWith("/src/pages/canvas/project.tsx")) visit(id, editor);
                if (file.endsWith("/src/pages/canvas/index.tsx") || file.endsWith("/src/lib/user-session.ts")) visit(id, beforeEditor);
                if (file.endsWith("/src/pages/create/index.tsx")) visit(id, consumers.create);
                if (file.endsWith("/src/pages/assets/index.tsx")) visit(id, consumers.assets);
                if (file.endsWith("/src/pages/canvas/shared.tsx")) visit(id, consumers.share);
                if (file.endsWith("/src/components/canvas/canvas-cloud-agent-panel.tsx")) visit(id, consumers.agent);
                // 登录、分享和独立欢迎页不能因使用公共组件而下载工作区外框。
                if (/\/src\/(?:pages\/auth\/|components\/layout\/client-root-init\.tsx$|welcome-application\.tsx$)/.test(file)) {
                    visit(id, standaloneModules);
                    visit(id, beforeEditor);
                }
            }
            for (const id of consumers.share) standaloneModules.add(id);
            for (const group of [entryModules, startupModules, layoutModules]) {
                for (const id of group) beforeEditor.add(id);
            }

            // 只收拢依赖均在现有入口内的叶子模块。按消费页面分组，避免助手或分享页反向引入编辑器。
            editorUtilities.clear();
            for (const id of editor) {
                if (beforeEditor.has(id) || !/[/\\]src[/\\].*\.tsx?$/.test(id) || /[/\\]node_modules[/\\]/.test(id)) continue;
                const info = this.getModuleInfo(id);
                if (!info || info.dynamicImporters.length || !info.importedIds.every((dep) => beforeEditor.has(dep))) continue;
                const names = Object.entries(consumers).filter(([, group]) => group.has(id)).map(([name]) => name);
                editorUtilities.set(id, ["canvas-utils", ...names].join("-"));
            }
        },
        outputOptions(options) {
            const splitting = typeof options.codeSplitting === "object" ? options.codeSplitting : {};
            return {
                ...options,
                codeSplitting: {
                    ...splitting,
                    groups: [
                        ...(splitting.groups || []),
                        {
                            name: "app-bootstrap",
                            test: (id) => startupModules.has(id) && !entryModules.has(id),
                            // Dedicated framework groups remain authoritative.
                            priority: 5,
                            minSize: 0,
                            includeDependenciesRecursively: false,
                        },
                        {
                            name: "workspace-shell",
                            test: (id) => layoutModules.has(id) && !entryModules.has(id) && !startupModules.has(id) && !standaloneModules.has(id),
                            priority: 4,
                            minSize: 0,
                            includeDependenciesRecursively: false,
                            entriesAware: true,
                            entriesAwareMergeThreshold: 64 * 1024,
                        },
                        {
                            name: (id) => editorUtilities.get(id),
                            test: (id) => editorUtilities.has(id),
                            priority: 3,
                            minSize: 0,
                            minShareCount: 2,
                            maxModuleSize: 20 * 1024,
                            entriesAware: true,
                            entriesAwareMergeThreshold: 20 * 1024,
                            includeDependenciesRecursively: false,
                        },
                    ],
                },
            };
        },
    };
}
