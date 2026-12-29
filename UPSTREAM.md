# 上游对应关系

本仓库 `skyqingname/gotocc-canvas` 是 GoToCC 画布（`huabu.gotocc.xyz`）的自有发行版。上游只有一个：`ddcat-ai/open-ai-canvas`。不从其他分叉挑提交。

## 当前整合的上游基线

| 项 | 值 |
| --- | --- |
| 上游 Release | `v1.9.2`（另整合上游 `main` 至 `140d1f70`） |
| 上游提交 | `140d1f70804bb5097f7fca9acd392ccfbb974e42` |
| 整合方式 | 初始基线为 `v1.9.2`。`.004` 通过合并提交 `2bcd7c49` 提前纳入 `main@140d1f70`，`.005` 沿用该基线 |

## 分支与来源

- `main` 是自有主干：上游 Release 加自有改动。自有开发从 `main` 开分支，经 PR 合回。
- 常规同步只按上游正式 Release tag 并入。`.004` 提前整合为单次例外。
- `.004` 已将 Bridge 上传目标记录为主序列 130，保留原名和校验值。后续合入的上游迁移在源码保留原编号，更新 `upstreamSchemaVersion`，`withLegacyBridgeMigration` 在生成本仓库执行计划时将上游 130 及以后顺延一位。新增自有迁移仍走独立序列。
- 本仓库不保存上游的 tag。自有发行 tag 与上游 tag 同名时，以“仓库 + tag + 提交”区分。
- 要回馈上游的修复，另在分叉 `skyqingname/open-ai-canvas` 开分支向上游提 PR，不从本仓库直接提。

## 并入上游新版本

```sh
git remote add upstream https://github.com/ddcat-ai/open-ai-canvas.git   # 首次
git fetch --no-tags upstream tag vX.Y.Z
git switch -c sync/vX.Y.Z origin/main
git merge --no-ff vX.Y.Z -m "merge: upstream vX.Y.Z"
```

解决冲突时以上游完整树为底，逐项保留下表的自有改动，不拿旧的自有整树覆盖上游。合并后更新本文件的基线与发行对应表，再经 PR 合入 `main`。

常见冲突：`VERSION` 改成新基线的 `-custom.001`；`CHANGELOG.md` 两边的条目都保留；`.github/workflows/publish-images.yml` 保留 GC-1 的三处改动；上游改了 `.github/dependabot.yml` 时保持删除。

## 版本号

自有发行写作 `vX.Y.Z-custom.NNN`：`X.Y.Z` 是整合的上游 Release，`NNN` 从 `001` 起，同一基线逐次加一。`VERSION`、`CHANGELOG.md` 的 `## vX.Y.Z-custom.NNN` 标题和 tag 三者一致，镜像标签是去掉 `v` 的同一串。

不用网关那种 `+custom.NNN`：画布更新器比较版本时丢弃 `+` 之后的部分，容器镜像标签也不能含 `+`。`-custom.NNN` 在更新器里按后缀数字排序，新基线总是更新。

## 自有改动

每加一项，在此表登记一行，并入上游时逐项核对。

| 编号 | 内容 | 涉及路径 | 引入 |
| --- | --- | --- | --- |
| GC-1 | 发布流水线：只在推 `v*` tag 时构建，不运行上游质量检查；`-custom.NNN` 发为正式版；镜像与更新器发布到本仓库所有者名下。删除 Dependabot 配置，依赖升级跟随上游 | `.github/workflows/publish-images.yml`、删除 `.github/dependabot.yml`；仓库设置里停用 Quality checks | `v1.9.2-custom.001` |
| GC-2 | Claude 渠道 Agent 同一轮的全部工具结果合并成一条用户消息回传（上游 PR #975 中上游尚未收录的一项） | `backend/internal/app/provider_text_agent.go` | `v1.9.2-custom.001` |
| GC-3 | 「Antigravity（官方 agy CLI）」渠道：安装官方 agy、登录、读取模型并经 agy 调用（上游 PR #1156） | `backend/internal/antigravity/`、`backend/internal/app/antigravity_channel.go`、`backend/internal/handler/admin_antigravity_routes.go`、`web/src/pages/admin/channels/antigravity-connection.tsx` 等 | `v1.9.2-custom.001` |
| GC-4 | 自有迁移序列 `gotocc_schema_migrations`（不占上游编号）。原画布 CLI `huabu` 与 `/api/open/v1` 已退役删除，改用内置 GO TO CANVAS Bridge 本地连接与双向 MCP（保留迁移 v2 记录签名兼容旧库） | `backend/internal/database/migrations_gotocc.go` | `v1.9.2-custom.002`（CLI 于 12-21 退役） |
| GC-5 | 封装技能：正文只在服务器端注入，按次收技能费并记分成流水，后台「技能分成」页与 CSV 导出；创作页技能选择器，输入栏控件排成一行 | `backend/internal/skills/skills_sealed.go`、`backend/internal/app/sealed_skill_task.go`、`backend/internal/app/skill_usage_admin.go`、`backend/internal/app/task_output.go`、`web/src/pages/create/creation-workspace.tsx`、`web/src/pages/admin/skills/skill-usage-page.tsx`、`web/src/styles/shared/model-picker.css`、`web/src/components/thinking-level-slider.css` 等 | `v1.9.2-custom.002` |
| GC-6 | 在线更新不保留数据库备份：Host Updater 去掉停服备份、备份磁盘预检和备份目录，回退只恢复旧配置与镜像；系统更新页去掉备份卡片。并入上游时，上游的数据库备份功能保持关闭 | `backend/internal/hostupdate/`、`backend/cmd/host-updater/main.go`、`scripts/install-host-updater.sh`、`web/src/pages/admin/settings/system-update-page.tsx`、`docs/content/docs/backend/system-update.mdx` | `v1.9.2-custom.002` |
| GC-7 | 封装技能根据用户选择逐层读取，平台承担内部导航费。创作页按会话对同一技能只收一次技能费，替代 GC-5 的按次收费。自有迁移 v3 增加会话凭证和唯一索引 | `backend/internal/app/sealed_skill_*.go`、`backend/internal/database/migrations_gotocc.go`、`backend/internal/repository/skill_usage.go`、`web/src/pages/create/` 等 | `v1.9.2-custom.003` |
| GC-8 | GO TO CANVAS 首屏、SSR 站点元数据、全尺寸光栅 Favicon、外观默认值、欢迎页及预览图、登录与导出文案、本地连接页面品牌对齐。站内更新日志仅列自有发行，插件展示与旧包兼容，保留技能原名和署名 | `web/index.html`、`web/public/`、`web/vite.config.ts`、`web/src/stores/use-appearance-store.ts`、`web/src/pages/welcome/`、`web/src/pages/bridge/`、`backend/internal/handler/site_index.go`、`backend/internal/app/appearance*.go`、`backend/internal/app/brand_gotocc.go`、`backend/internal/auth/` 等 | `v1.9.2-custom.004` |
| GC-9 | 提前合入多平台「素材解析」（上游 PR #1288，数据库日志表迁入自有迁移 v4）以及经审查的提速与画布交互优化（#1274 十五项画布交互优化、#1127 画布保存按归属并行锁、#896 外链参考图免预下载、#1252 模型保存仅校验价格版本、#912 创作输入框粘贴参考媒体） | `backend/internal/app/media_parse*.go`、`backend/internal/mediaparse/`、`backend/internal/database/migrations_gotocc.go`、`backend/internal/app/canvas_storage_lock.go`、`web/src/pages/workbench/media-parse*`、`web/src/components/canvas/` 等 | `v1.9.2-custom.004` |
| GC-10 | 作品保存恢复与本地连接可靠性修复：已落盘视频登记失败可幂等恢复，桥接批授权与排队上传目标持久化，MCP 画布写入、回执摘要、重投递和节点删除连线保持一致 | backend/internal/app/task_media_recovery.go、backend/internal/app/bridge_jobs.go、backend/internal/app/bridge_mcp_proxy.go、backend/internal/app/bridge_session_grants.go、backend/internal/repository/bridge.go、yingce-bridge/internal/gate/、yingce-bridge/internal/ledger/ | v1.9.2-custom.004 |
| GC-11 | 创作历史部分同步、技能费关联查询、迁移 130 兼容与旧版回退检查，Bridge 画布操作、取消确认和自有安装包发行 | `backend/internal/`、`web/src/`、`yingce-bridge/`、`scripts/bridge/`、`.github/workflows/bridge-release.yml` | `v1.9.2-custom.005` |
| GC-12 | 生成作品下载断流后按强 ETag 续传，跨域跳转剥离渠道凭据，原任务加密检查点保存续传位置。已打开的画布自动接回后台恢复的作品 | `backend/internal/app/task_media_{download,recovery,storage}.go`、`web/src/pages/canvas/use-canvas-generation.ts` | `v1.9.2-custom.006` |
| GC-13 | 按渠道和 HTTPS 存储主机限定下载备用线路，直连中断后经本地 SOCKS5 套接字续传，连接故障可回落 | `backend/internal/app/task_media_download.go`、`backend/internal/app/task_media_fallback_gotocc.go`、`backend/internal/outbound/media_socks_gotocc.go` | `v1.9.2-custom.007` |
| GC-14 | 移植上游 [#1260](https://github.com/ddcat-ai/open-ai-canvas/pull/1260) `043429c5`、[#1261](https://github.com/ddcat-ai/open-ai-canvas/pull/1261) `ce9f2c0d`、[#1262](https://github.com/ddcat-ai/open-ai-canvas/pull/1262) `d634c60c` 和 [#1121](https://github.com/ddcat-ai/open-ai-canvas/pull/1121) `3e319f78` 的保存、历史找回和当轮回执逻辑，保留自有排队、订单、技能费及素材绑定处理 | `web/src/services/user-data-sync.ts`、`web/src/pages/canvas/`、`backend/internal/app/task_history.go`、`backend/internal/repository/repository_tasks.go` | `v1.9.2-custom.008` |
| GC-15 | 在已有 Bridge 和 MCP 上独立实现 [#1313](https://github.com/ddcat-ai/open-ai-canvas/pull/1313) 涉及的旧连线兼容、重复连接去重、既有媒体绑定和提示词同步。未引入该 PR 源码或新版 CLI | `backend/internal/canvas/document/connection_fields.go`、`backend/internal/app/bridge_input.go`、`yingce-bridge/internal/localmcp/` | `v1.9.2-custom.008` |
| GC-16 | 首页图片模式复用小布的上下文预算和工具调用。GPT-6 Luna 使用系统模型报价并单独结算，生图沿用用户选择，重试已绑定的图片任务复用原方案 | `web/src/pages/create/`、`backend/internal/app/task_creation.go`、`backend/internal/app/creation_history.go` | `v1.9.2-custom.008` |
| GC-17 | 自有改动使用 Apache-2.0，保留既有上游 MIT 授权及第三方通知，构建镜像随附许可 | `LICENSE`、`NOTICE`、`LICENSES/MIT.txt`、两份 Dockerfile | `v1.9.2-custom.008` |
| GC-18 | GO TO CANVAS Bridge 桌面客户端、命令行、安装与 Skill 使用自有品牌。沿用设备身份及协议，配套 `bridge-v2.0.0-alpha.2` | `web/src/pages/bridge/`、`backend/internal/app/bridge_auth.go`、`yingce-bridge/`、`yingce-bridge-desktop/`、`scripts/bridge/`、`.github/workflows/bridge-release.yml` | `v1.9.2-custom.008` |

## 发行对应

| 自有发行 | 上游 Release | 上游提交 | 状态 |
| --- | --- | --- | --- |
| `v1.9.2-custom.001` | `v1.9.2` | `ff1211f762c9922e5b7ea89e7da69243be1e4c11` | 2026-12-15 发布 |
| `v1.9.2-custom.002` | `v1.9.2` | `ff1211f762c9922e5b7ea89e7da69243be1e4c11` | 2026-12-16 发布 |
| `v1.9.2-custom.003` | `v1.9.2` | `ff1211f762c9922e5b7ea89e7da69243be1e4c11` | 2026-12-16 发布 |
| `v1.9.2-custom.004` | `v1.9.2` + `main@140d1f70` | `140d1f70804bb5097f7fca9acd392ccfbb974e42` | 2026-12-21 发布，`3e8b65b5` |
| `v1.9.2-custom.005` | `v1.9.2` + `main@140d1f70` | `140d1f70804bb5097f7fca9acd392ccfbb974e42` | 2026-12-21 发布 |
| `v1.9.2-custom.006` | `v1.9.2` + `main@140d1f70` | `140d1f70804bb5097f7fca9acd392ccfbb974e42` | 2026-12-25 发布 |
| `v1.9.2-custom.007` | `v1.9.2` + `main@140d1f70` | `140d1f70804bb5097f7fca9acd392ccfbb974e42` | 2026-12-25 发布 |
| `v1.9.2-custom.008` | `v1.9.2` + `main@140d1f70` | `140d1f70804bb5097f7fca9acd392ccfbb974e42` | 2026-12-29 发布，配套 Bridge `2.0.0-alpha.2` |
