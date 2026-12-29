package app

import (
	"encoding/json"
	"errors"
	"strings"

	"gorm.io/gorm"
	"yingce/backend/internal/model"
)

// Existing library assets keep their ownership, version and quota. No remote
// fetch or asset creation takes place while interpreting an MCP batch.
func (s *Service) bridgeInputAsset(userID string, op map[string]any) (*model.Asset, string, error) {
	assetID, resourceID := bridgeNodeID(op["assetId"]), bridgeNodeID(op["resourceId"])
	if op["assetId"] == nil && op["resourceId"] == nil && op["storageKey"] == nil {
		return nil, "", nil
	}
	if (op["assetId"] != nil && assetID == "") || (op["resourceId"] != nil && validCanvasResourceID(resourceID) == "") {
		return nil, "", BadAuthRequest("素材或资源 ID 无效")
	}
	if op["storageKey"] != nil {
		key := canvasResourceID(bridgeNodeID(op["storageKey"]))
		if key == "" || (resourceID != "" && resourceID != key) {
			return nil, "", BadAuthRequest("素材引用不一致")
		}
		resourceID = key
	}
	var asset *model.Asset
	var err error
	if assetID != "" {
		asset, err = s.repo.AssetForUser(userID, assetID)
	} else {
		asset, err = s.repo.CanvasAssetForResource(userID, resourceID)
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, "", NotFound("请先在当前账号的素材库中保存素材")
	}
	if err != nil {
		return nil, "", err
	}
	var payload struct {
		Data struct {
			StorageKey string `json:"storageKey"`
		} `json:"data"`
	}
	if asset.Status == model.AssetVersionStatusArchived || json.Unmarshal([]byte(asset.PayloadJSON), &payload) != nil {
		return nil, "", BadAuthRequest("素材不可用")
	}
	id := canvasResourceID(payload.Data.StorageKey)
	if id == "" || (resourceID != "" && resourceID != id) {
		return nil, "", BadAuthRequest("素材与资源不匹配")
	}
	file, err := s.repo.ResourceForUser(userID, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, "", NotFound("素材文件不存在")
	}
	if err != nil {
		return nil, "", err
	}
	kind := normalizeResourceKind("", strings.ToLower(file.MimeType))
	if file.Status != model.ResourceStatusReady || kind == "file" || asset.Kind != kind {
		return nil, "", BadAuthRequest("素材文件未就绪或格式不匹配")
	}
	return asset, id, nil
}
