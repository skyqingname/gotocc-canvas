package app

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"
	canvasdoc "yingce/backend/internal/canvas/document"
	"yingce/backend/internal/kernel"
	"yingce/backend/internal/model"
)

// BridgeMCPCanvasSummary exposes compact metadata so local Codex / Claude Code
// never pulls megabyte canvas blobs into context unless explicitly requested.
type BridgeMCPCanvasSummary struct {
	ID              string `json:"id"`
	Title           string `json:"title"`
	Revision        int64  `json:"revision"`
	NodeCount       int    `json:"nodeCount"`
	ConnectionCount int    `json:"connectionCount"`
	UpdatedAt       string `json:"updatedAt"`
}

type BridgeMCPCanvasOpRequest struct {
	ExpectedRevision int64            `json:"expectedRevision"`
	Ops              []map[string]any `json:"ops"`
}

// BridgeMCPListCanvases serves `gotocanvas-bridge mcp` using the bound device identity.
func (s *Service) BridgeMCPListCanvases(device *model.BridgeDevice, limit int) ([]BridgeMCPCanvasSummary, error) {
	if err := s.requireLocalBridgeEnabled(); err != nil {
		return nil, err
	}
	if device == nil || device.Status != "active" {
		return nil, kernel.Unauthorized("设备未授权")
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	page, err := s.UserCanvasProjectsPage(device.UserID, 1, limit, "", "", "updated")
	if err != nil {
		return nil, err
	}
	return bridgeCanvasSummaries(page.Projects), nil
}

func bridgeCanvasSummaries(projects []CanvasLibrarySummary) []BridgeMCPCanvasSummary {
	out := make([]BridgeMCPCanvasSummary, 0, len(projects))
	for _, item := range projects {
		title := item.Title
		if title == "" {
			title = item.ID
		}
		out = append(out, BridgeMCPCanvasSummary{
			ID:              item.ID,
			Title:           title,
			Revision:        item.Revision,
			NodeCount:       item.NodeCount,
			ConnectionCount: item.ConnectionCount,
			UpdatedAt:       item.UpdatedAt.UTC().Format("2006-01-02T15:04:05Z"),
		})
	}
	return out
}

func (s *Service) BridgeMCPGetCanvas(device *model.BridgeDevice, canvasID string) (map[string]any, error) {
	row, doc, err := s.readBridgeCanvas(device, canvasID)
	if err != nil {
		return nil, err
	}
	nodes := bridgeNodeSummaries(doc.Nodes, 80)
	title := doc.Title
	if title == "" {
		title = doc.Name
	}
	return map[string]any{
		"id":              row.ID,
		"title":           title,
		"revision":        row.Revision,
		"nodeCount":       len(doc.Nodes),
		"connectionCount": len(doc.Connections),
		"truncatedNodes":  len(doc.Nodes) > 80,
		"nodes":           nodes,
		"connections":     doc.Connections[:min(len(doc.Connections), 120)],
	}, nil
}

// bridgeCanvasConnection 生成画布前端使用的标准连线对象。字段必须是 fromNodeId/toNodeId：
// 前端画布同步 rebase 会按端点过滤连线，写成 from/to/source/target 会被当成无效连线回写清空。
func bridgeCanvasConnection(fromID, toID string) map[string]any {
	return map[string]any{
		"id":              "conn_" + newID(),
		"fromNodeId":      fromID,
		"toNodeId":        toID,
		"fromAnchorRatio": 0.5,
		"toAnchorRatio":   0.5,
	}
}

func bridgeNodeByID(nodes []map[string]any, id string) map[string]any {
	for _, node := range nodes {
		if stringValue(node["id"]) == id {
			return node
		}
	}
	return nil
}

func canvasConnectionExists(conns []map[string]any, fromID, toID string) bool {
	for _, conn := range conns {
		if conn["fromNodeId"] == fromID && conn["toNodeId"] == toID {
			return true
		}
	}
	return false
}

func (s *Service) BridgeMCPApplyCanvasOps(device *model.BridgeDevice, canvasID string, req BridgeMCPCanvasOpRequest) (map[string]any, error) {
	if err := s.requireActiveBridgeDevice(device); err != nil {
		return nil, err
	}
	if len(req.Ops) == 0 || len(req.Ops) > 25 {
		return nil, kernel.BadAuthRequest("ops 数量必须在 1 到 25 之间")
	}
	row, err := s.repo.CanvasProjectForUser(device.UserID, strings.TrimSpace(canvasID))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, kernel.NotFound("画布不存在或无权访问")
	}
	if err != nil {
		return nil, err
	}
	if req.ExpectedRevision < 0 {
		return nil, kernel.BadAuthRequest("画布版本不能为负数")
	}
	if row.Revision != req.ExpectedRevision {
		return nil, kernel.NewAppError(409, "画布版本已更新，请先重新读取画布状态再提交修改")
	}
	payload, err := creationDocument(row.PayloadJSON)
	if err != nil {
		return nil, kernel.BadAuthRequest("画布内容无法解析")
	}
	for _, field := range []string{"nodes", "connections"} {
		if payload[field] == nil {
			payload[field] = []any{}
		}
		if _, err := creationObjects(payload[field]); err != nil {
			return nil, err
		}
	}
	nodes := toSliceMap(payload["nodes"])
	conns := toSliceMap(payload["connections"])
	repaired := canvasdoc.NormalizeBridgeConnections(conns)
	pending := make(bridgeMediaBindings)
	kinds, err := s.bridgeResourceKinds(device.UserID, req.Ops)
	if err != nil {
		return nil, err
	}
	applied := 0
	added := []string{}
	for _, op := range req.Ops {
		opType, _ := op["type"].(string)
		switch opType {
		case "add_node":
			nodeID := strings.TrimSpace(stringValue(op["nodeId"]))
			if nodeID == "" {
				nodeID = "node_" + newID()
			}
			if bridgeNodeByID(nodes, nodeID) != nil {
				return nil, kernel.BadAuthRequest("节点 ID 已存在: " + nodeID)
			}
			// 旧版按素材 ID 绑定，新版还可直接绑定本次上传的资源。
			var asset *model.Asset
			if op["assetId"] != nil || op["storageKey"] != nil {
				var id string
				asset, id, err = s.bridgeInputAsset(device.UserID, op)
				if err != nil {
					return nil, err
				}
				if op["nodeType"] != nil && stringValue(op["nodeType"]) != asset.Kind {
					return nil, BadAuthRequest("素材类型与节点不一致")
				}
				op["resourceId"], op["nodeType"] = id, asset.Kind
			}
			node, err := newBridgeNode(nodes, nodeID, op, kinds)
			if err != nil {
				return nil, err
			}
			if asset != nil {
				node["metadata"].(map[string]any)["assetId"] = asset.ID
			}
			for _, field := range []string{"width", "height", "prompt"} {
				if v, ok := op[field]; ok {
					if err := patchBridgeNode(node, field, v); err != nil {
						return nil, err
					}
				}
			}
			if fromID := strings.TrimSpace(stringValue(op["connectFrom"])); fromID != "" {
				if fromID == nodeID {
					return nil, kernel.BadAuthRequest("节点不能连接到自身")
				}
				from := bridgeNodeByID(nodes, fromID)
				if from == nil {
					return nil, kernel.NotFound("连线起点节点不存在: " + fromID)
				}
				pending.prepareEndpoint(from)
				conns = append(conns, bridgeCanvasConnection(fromID, nodeID))
			}
			if resourceID := stringValue(node["resourceId"]); resourceID != "" {
				pending[nodeID] = resourceID
			}
			nodes = append(nodes, node)
			added = append(added, nodeID)
			applied++
		case "update_node":
			targetID := strings.TrimSpace(stringValue(op["nodeId"]))
			patch, _ := op["patch"].(map[string]any)
			if targetID == "" || len(patch) == 0 {
				return nil, kernel.BadAuthRequest("update_node 必须提供 nodeId 和非空 patch")
			}
			target := bridgeNodeByID(nodes, targetID)
			if target == nil {
				return nil, kernel.NotFound("目标节点不存在: " + targetID)
			}
			if pos, ok := patch["position"]; ok && target["type"] == "frame" {
				if err := moveBridgeFrameChildren(nodes, target, pos); err != nil {
					return nil, err
				}
			}
			if err := updateBridgeNode(target, patch); err != nil {
				return nil, err
			}
			applied++
		case "connect_nodes":
			fromID, toID := canvasdoc.ConnectionEndpoints(op)
			if fromID == "" || toID == "" {
				return nil, kernel.BadAuthRequest("connect_nodes 必须提供 fromNodeId 和 toNodeId")
			}
			if fromID == toID {
				return nil, kernel.BadAuthRequest("节点不能连接到自身")
			}
			from, to := bridgeNodeByID(nodes, fromID), bridgeNodeByID(nodes, toID)
			if from == nil {
				return nil, kernel.NotFound("连线起点节点不存在: " + fromID)
			}
			if to == nil {
				return nil, kernel.NotFound("连线终点节点不存在: " + toID)
			}
			pair := [2]string{fromID, toID}
			fromChanged := pending.prepareEndpoint(from)
			toChanged := pending.prepareEndpoint(to)
			if !canvasConnectionExists(conns, fromID, toID) {
				conns = append(conns, bridgeCanvasConnection(fromID, toID))
			} else if !repaired[pair] && !fromChanged && !toChanged {
				continue
			}
			delete(repaired, pair)
			applied++
		case "delete_node":
			targetID := strings.TrimSpace(stringValue(op["nodeId"]))
			if targetID == "" {
				return nil, kernel.BadAuthRequest("delete_node 必须提供 nodeId")
			}
			if bridgeNodeByID(nodes, targetID) == nil {
				return nil, kernel.NotFound("目标节点不存在: " + targetID)
			}
			delete(pending, targetID)
			filtered := nodes[:0]
			for _, n := range nodes {
				if stringValue(n["id"]) != targetID {
					if n["parentId"] == targetID {
						delete(n, "parentId")
					}
					filtered = append(filtered, n)
				}
			}
			nodes = filtered
			keptConns := conns[:0]
			for _, c := range conns {
				from, to := canvasdoc.ConnectionEndpoints(c)
				if from == targetID || to == targetID {
					delete(repaired, [2]string{from, to})
					continue
				}
				keptConns = append(keptConns, c)
			}
			conns = keptConns
			applied++
		default:
			return nil, kernel.BadAuthRequest("不支持的画布操作类型: " + opType)
		}
	}
	summary := UserDataSummary{
		ID: row.ID, Title: row.Title, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, Revision: row.Revision,
	}
	if applied > 0 || len(repaired) > 0 {
		payload["id"] = row.ID
		payload["nodes"] = nodes
		payload["connections"] = conns
		payload["revision"] = row.Revision
		payload["expectedRevision"] = row.Revision
		summary, err = s.saveBridgeCanvas(device.UserID, payload, nodes, pending)
		if err != nil {
			return nil, err
		}
	}
	return map[string]any{
		"canvasId":     row.ID,
		"applied":      applied,
		"addedNodeIds": added,
		"revision":     summary.Revision,
		"summary":      summary,
	}, nil
}

func (s *Service) BridgeMCPListAssets(device *model.BridgeDevice, limit int) ([]map[string]any, error) {
	if err := s.requireLocalBridgeEnabled(); err != nil {
		return nil, err
	}
	if device == nil || device.Status != "active" {
		return nil, kernel.Unauthorized("设备未授权")
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	assets, err := s.repo.AssetSummaries(device.UserID)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, min(len(assets), limit))
	for i, a := range assets {
		if i >= limit {
			break
		}
		out = append(out, map[string]any{
			"id":        a.ID,
			"title":     a.Title,
			"kind":      a.Kind,
			"category":  a.Category,
			"status":    a.Status,
			"updatedAt": a.UpdatedAt,
		})
	}
	return out, nil
}

func (s *Service) BridgeMCPGetTask(device *model.BridgeDevice, taskID string) (map[string]any, error) {
	if err := s.requireLocalBridgeEnabled(); err != nil {
		return nil, err
	}
	if device == nil || device.Status != "active" {
		return nil, kernel.Unauthorized("设备未授权")
	}
	task, err := s.repo.TaskForUser(device.UserID, strings.TrimSpace(taskID))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, kernel.NotFound("任务不存在或无权访问")
	}
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"id":       task.ID,
		"type":     task.Type,
		"status":   task.Status,
		"stage":    task.Stage,
		"progress": task.Progress,
		"error":    task.Error,
	}
	if strings.TrimSpace(task.ResultJSON) != "" {
		var result any
		if json.Unmarshal([]byte(task.ResultJSON), &result) == nil {
			out["result"] = result
		}
	}
	return out, nil
}

func toSliceMap(v any) []map[string]any {
	raw, ok := v.([]any)
	if !ok {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func bridgeNodeID(value any) string {
	id, _ := value.(string)
	return strings.TrimSpace(id)
}

func bridgeRichText(node map[string]any) string {
	if text, ok := node["text"].(string); ok {
		return text
	}
	if node["type"] == "hardBreak" {
		return "\n"
	}
	children, _ := node["content"].([]any)
	var out strings.Builder
	for i, item := range children {
		child, _ := item.(map[string]any)
		if i > 0 && (node["type"] == "doc" || child["type"] == "paragraph") {
			out.WriteByte('\n')
		}
		out.WriteString(bridgeRichText(child))
	}
	return out.String()
}

func bridgePosition(value any) (float64, float64, bool) {
	pos, _ := value.(map[string]any)
	x, xOK := pos["x"].(float64)
	y, yOK := pos["y"].(float64)
	return x, y, xOK && yOK && math.Abs(x) <= 1e6 && math.Abs(y) <= 1e6
}

func moveBridgeFrameChildren(nodes []map[string]any, frame map[string]any, value any) error {
	x, y, oldOK := bridgePosition(frame["position"])
	nx, ny, newOK := bridgePosition(value)
	if !oldOK || !newOK {
		return kernel.BadAuthRequest("背板位置无效")
	}
	for _, child := range nodes {
		if child["parentId"] != frame["id"] {
			continue
		}
		cx, cy, ok := bridgePosition(child["position"])
		if !ok || math.Abs(cx+nx-x) > 1e6 || math.Abs(cy+ny-y) > 1e6 {
			return kernel.BadAuthRequest("背板内节点位置无效")
		}
		child["position"] = map[string]any{"x": cx + nx - x, "y": cy + ny - y}
	}
	return nil
}

func patchBridgeNode(node map[string]any, field string, value any) error {
	switch field {
	case "prompt":
		prompt, valid := value.(string)
		capability, known := cloudAgentNodeCapabilityForNode(node)
		meta, _ := node["metadata"].(map[string]any)
		if !valid || !known || capability.GenerationMode == "" || meta == nil || utf8.RuneCountInString(prompt) > 8000 {
			return BadAuthRequest("提示词无效或节点不支持生成")
		}
		meta["prompt"], meta["composerContent"] = prompt, prompt
		if spec, ok := meta["generationSpec"].(map[string]any); ok {
			spec["prompt"] = prompt
		}
	case "width", "height":
		size, ok := value.(float64)
		if !ok || size <= 0 || size > 1e6 {
			return kernel.BadAuthRequest("节点尺寸无效")
		}
		node[field] = size
	default:
		return kernel.BadAuthRequest("不支持的节点修改字段")
	}
	return nil
}
