# 上游对应关系

本仓库 `skyqingname/gotocc-canvas` 是 GoToCC 画布（`huabu.gotocc.xyz`）的自有发行版。上游只有一个：`ddcat-ai/open-ai-canvas`。不从其他分叉挑提交。

## 当前整合的上游基线

| 项 | 值 |
| --- | --- |
| 上游 Release | `v1.9.2` |
| 上游提交 | `ff1211f762c9922e5b7ea89e7da69243be1e4c11` |
| 整合方式 | 本仓库 `main` 直接从该提交起步，此前历史与上游一致 |

## 分支与来源

- `main` 是自有主干：上游 Release 加自有改动。自有开发从 `main` 开分支，经 PR 合回。
- 上游只按正式 Release tag 并入，不跟上游 `main` 的中间提交。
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

## 自有改动

暂无。每加一项，在此表登记一行，并入上游时逐项核对。

| 编号 | 内容 | 涉及路径 | 引入 |
| --- | --- | --- | --- |

## 发行对应

| 自有发行 | 上游 Release | 上游提交 | 状态 |
| --- | --- | --- | --- |
| 暂无 | `v1.9.2` | `ff1211f762c9922e5b7ea89e7da69243be1e4c11` | 仅整合源码，未发行 |
