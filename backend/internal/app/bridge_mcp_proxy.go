package app

import (
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"
	"yingce/backend/internal/canvas/document"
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
	ExpectedRevision *int64           `json:"expectedRevision"`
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
	out := make([]BridgeMCPCanvasSummary, 0, len(page.Projects))
	for _, item := range page.Projects {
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
	return out, nil
}

func (s *Service) BridgeMCPGetCanvas(device *model.BridgeDevice, canvasID string) (map[string]any, error) {
	if err := s.requireLocalBridgeEnabled(); err != nil {
		return nil, err
	}
	if device == nil || device.Status != "active" {
		return nil, kernel.Unauthorized("设备未授权")
	}
	row, err := s.repo.CanvasProjectForUser(device.UserID, strings.TrimSpace(canvasID))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, kernel.NotFound("画布不存在或无权访问")
	}
	if err != nil {
		return nil, err
	}
	var doc struct {
		ID          string           `json:"id"`
		Name        string           `json:"name"`
		Title       string           `json:"title"`
		Nodes       []map[string]any `json:"nodes"`
		Connections []map[string]any `json:"connections"`
	}
	if err := json.Unmarshal([]byte(row.PayloadJSON), &doc); err != nil {
		return nil, kernel.BadAuthRequest("画布内容无法解析")
	}
	for _, edge := range doc.Connections {
		document.NormalizeConnection(edge)
	}
	nodes := make([]map[string]any, 0, min(len(doc.Nodes), 80))
	for i, n := range doc.Nodes {
		if i >= 80 {
			break
		}
		meta, _ := n["metadata"].(map[string]any)
		content, ok := meta["content"].(string)
		if !ok {
			content, _ = n["content"].(string) // legacy Bridge nodes
		}
		if rich, ok := meta["richText"].(map[string]any); ok && (content == "" || meta["textFormat"] != "markdown") {
			content = bridgeRichText(rich)
		}
		nodes = append(nodes, map[string]any{
			"id":      n["id"],
			"type":    n["type"],
			"title":   n["title"],
			"content": truncateRunes(content, 240),
			"assetId": meta["assetId"], "storageKey": meta["storageKey"],
			"prompt":           truncateRunes(stringValue(meta["prompt"]), 240),
			"contentTruncated": utf8.RuneCountInString(content) > 240,
			"width":            n["width"], "height": n["height"],
			"position": n["position"],
		})
	}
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

func (s *Service) BridgeMCPApplyCanvasOps(device *model.BridgeDevice, canvasID string, req BridgeMCPCanvasOpRequest) (map[string]any, error) {
	if err := s.requireLocalBridgeEnabled(); err != nil {
		return nil, err
	}
	if device == nil || device.Status != "active" {
		return nil, kernel.Unauthorized("设备未授权")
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
	if req.ExpectedRevision == nil || *req.ExpectedRevision < 0 {
		return nil, kernel.BadAuthRequest("请先读取画布，提供有效的 expectedRevision")
	}
	if row.Revision != *req.ExpectedRevision {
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
	}
	byID, err := creationObjects(payload["nodes"])
	if err != nil {
		return nil, err
	}
	if _, err := creationObjects(payload["connections"]); err != nil {
		return nil, err
	}
	nodes := payload["nodes"].([]any)
	conns := payload["connections"].([]any)
	repaired := false
	for _, raw := range conns {
		if document.NormalizeConnection(raw.(map[string]any)) {
			repaired = true
		}
	}
	applied := 0
	added := []string{}
operations:
	for _, op := range req.Ops {
		opType, _ := op["type"].(string)
		nodeID := bridgeNodeID(op["nodeId"])
		switch opType {
		case "add_node":
			if _, supplied := op["nodeId"]; !supplied {
				nodeID = "node_" + newID()
			}
			if nodeID == "" || byID[nodeID] != nil {
				return nil, kernel.BadAuthRequest("节点 ID 无效或重复")
			}
			asset, resourceID, err := s.bridgeInputAsset(device.UserID, op)
			if err != nil {
				return nil, err
			}
			nodeType, _ := op["nodeType"].(string)
			if asset != nil {
				if op["nodeType"] != nil && nodeType != asset.Kind {
					return nil, BadAuthRequest("素材类型与节点不一致")
				}
				nodeType = asset.Kind
			} else if op["nodeType"] == nil {
				nodeType = "text"
			}
			spec, ok := cloudAgentNodeCapabilityForType(nodeType)
			if !ok || spec.CreateMetadata == nil || spec.Variant != nil {
				return nil, kernel.BadAuthRequest("不支持新增此类型的节点")
			}
			content, text := op["content"].(string)
			if op["content"] != nil && (!text || utf8.RuneCountInString(content) > 8000 || (content != "" && spec.Type != "text" && spec.GenerationMode == "")) {
				return nil, kernel.BadAuthRequest("节点正文格式无效、超长或不适用于该类型")
			}
			offset := float64(120 + applied*40)
			meta := spec.Metadata(content)
			if asset != nil {
				meta["assetId"], meta["storageKey"], meta["content"] = asset.ID, "resource:"+resourceID, resourceFileURL(resourceID)
			}
			node := creationAddedNode(CreationCanvasOp{ID: nodeID, NodeType: spec.Type, X: &offset, Y: &offset, Metadata: meta})
			for _, field := range []string{"title", "position", "width", "height"} {
				if value, present := op[field]; present {
					if err := patchBridgeNode(node, field, value); err != nil {
						return nil, err
					}
				}
			}
			byID[nodeID] = node
			nodes = append(nodes, node)
			added = append(added, nodeID)
			applied++
		case "update_node":
			patch, _ := op["patch"].(map[string]any)
			if nodeID == "" || len(patch) == 0 {
				return nil, kernel.BadAuthRequest("update_node 必须提供 nodeId 和 patch")
			}
			node := byID[nodeID]
			if node == nil {
				return nil, kernel.NotFound("目标节点不存在")
			}
			for field, value := range patch {
				if field == "position" && node["type"] == "frame" {
					if err := moveBridgeFrameChildren(byID, node, value); err != nil {
						return nil, err
					}
				}
				if err := patchBridgeNode(node, field, value); err != nil {
					return nil, err
				}
			}
			applied++
		case "connect_nodes":
			fromID, toID := bridgeNodeID(op["fromNodeId"]), bridgeNodeID(op["toNodeId"])
			from, to := byID[fromID], byID[toID]
			if from == nil || to == nil || fromID == toID || from["type"] == "frame" || to["type"] == "frame" {
				return nil, kernel.BadAuthRequest("连线端点无效")
			}
			for _, raw := range conns {
				a, b := bridgeEndpoints(raw.(map[string]any))
				if a == fromID && b == toID {
					continue operations
				}
			}
			conns = append(conns, map[string]any{
				"id":         "conn_" + newID(),
				"fromNodeId": fromID,
				"toNodeId":   toID,
			})
			applied++
		case "delete_node":
			if byID[nodeID] == nil {
				return nil, kernel.NotFound("目标节点不存在")
			}
			delete(byID, nodeID)
			nodes = slices.DeleteFunc(nodes, func(raw any) bool {
				n := raw.(map[string]any)
				if n["parentId"] == nodeID {
					delete(n, "parentId")
				}
				return n["id"] == nodeID
			})
			conns = slices.DeleteFunc(conns, func(raw any) bool {
				fromID, toID := bridgeEndpoints(raw.(map[string]any))
				return fromID == nodeID || toID == nodeID
			})
			if selected, ok := payload["selectedNodeIds"].([]any); ok {
				payload["selectedNodeIds"] = slices.DeleteFunc(selected, func(id any) bool { return id == nodeID })
			}
			applied++
		default:
			return nil, kernel.BadAuthRequest("不支持的画布操作类型: " + opType)
		}
	}
	if applied == 0 && !repaired {
		return map[string]any{"canvasId": row.ID, "applied": 0, "addedNodeIds": added, "revision": row.Revision, "summary": UserDataSummary{ID: row.ID, Title: row.Title, Revision: row.Revision, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt}}, nil
	}
	if applied == 0 && repaired {
		applied = 1
	}
	payload["id"] = row.ID
	payload["nodes"] = nodes
	payload["connections"] = conns
	payload["revision"] = row.Revision
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	summary, err := s.UpsertUserCanvasProject(device.UserID, raw)
	if err != nil {
		return nil, err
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
	return map[string]any{
		"id":       task.ID,
		"type":     task.Type,
		"status":   task.Status,
		"stage":    task.Stage,
		"progress": task.Progress,
		"error":    task.Error,
	}, nil
}

func bridgeNodeID(value any) string {
	id, _ := value.(string)
	return strings.TrimSpace(id)
}

func bridgeEndpoints(conn map[string]any) (string, string) {
	first := func(keys ...string) string {
		for _, key := range keys {
			if id := bridgeNodeID(conn[key]); id != "" {
				return id
			}
		}
		return ""
	}
	return first("fromNodeId", "from", "source"), first("toNodeId", "to", "target")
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

func moveBridgeFrameChildren(nodes map[string]map[string]any, frame map[string]any, value any) error {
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
	case "title":
		title, ok := value.(string)
		if !ok || utf8.RuneCountInString(title) > 120 {
			return kernel.BadAuthRequest("节点标题无效或超过 120 字")
		}
		node["title"] = title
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
	case "content":
		text, ok := value.(string)
		if node["type"] != "text" || !ok || utf8.RuneCountInString(text) > 8000 {
			return kernel.BadAuthRequest("只允许更新文本节点的正文，最多 8000 字")
		}
		meta, ok := node["metadata"].(map[string]any)
		if !ok {
			if node["metadata"] != nil {
				return kernel.BadAuthRequest("节点元数据无效")
			}
			meta = map[string]any{}
			node["metadata"] = meta
		}
		meta["content"] = text
		delete(meta, "richText")
		delete(node, "content")
	case "position":
		x, y, ok := bridgePosition(value)
		if !ok {
			return kernel.BadAuthRequest("节点位置需要有效的 x 和 y")
		}
		node["position"] = map[string]any{"x": x, "y": y}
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
