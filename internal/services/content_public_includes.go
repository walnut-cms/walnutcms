package services

import (
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/models"
)

func (s *ContentService) resolvePublicIncludes(siteID string, contentType models.ContentType, fields models.JSONMap, include []string, chain []string) error {
	resolve, err := s.publicIncludeResolver(siteID, contentType, include, chain, fields)
	if err != nil {
		return err
	}
	return resolve(fields)
}

// publicIncludeResolver expands media and reference fields. chain is the
// request's locale chain: referenced entries resolve to their translation
// along it, and assets to their alt text and caption along it.
func (s *ContentService) publicIncludeResolver(siteID string, contentType models.ContentType, include []string, chain []string, documents ...map[string]interface{}) (func(models.JSONMap) error, error) {
	includeSet := make(map[string]bool, len(include))
	for _, item := range include {
		includeSet[strings.TrimSpace(item)] = true
	}
	mediaRequested, referencesRequested := includeSet["media"], includeSet["references"]
	if !mediaRequested && !referencesRequested {
		return func(models.JSONMap) error { return nil }, nil
	}
	schema, err := contentType.DecodeSchema()
	if err != nil {
		return nil, err
	}
	var mediaAssets map[string]models.Asset
	if mediaRequested {
		mediaAssets, err = s.loadPublicMediaAssets(siteID, schema.Fields, chain, documents...)
		if err != nil {
			return nil, err
		}
	}
	var references map[string]models.JSONMap
	if referencesRequested {
		references, err = s.loadPublicReferences(siteID, schema.Fields, chain, documents...)
		if err != nil {
			return nil, err
		}
	}

	var resolveField func(field models.ContentField, value any) (any, error)
	resolveField = func(field models.ContentField, value any) (any, error) {
		switch field.Type {
		case "media":
			if !mediaRequested {
				return value, nil
			}
			return resolveMediaFieldFromAssets(field, value, mediaAssets)
		case "reference":
			if !referencesRequested {
				return value, nil
			}
			return resolveReferenceFieldFromEntries(field, value, references)
		case "block_list":
			items, ok := value.([]interface{})
			if !ok {
				return value, nil
			}

			blockByKey := make(map[string]models.ContentBlock, len(field.Blocks))
			for _, block := range field.Blocks {
				blockByKey[block.Key] = block
			}

			for index, rawItem := range items {
				itemMap, ok := rawItem.(map[string]interface{})
				if !ok {
					continue
				}
				blockType, _ := itemMap["_blockType"].(string)
				block, ok := blockByKey[blockType]
				if !ok {
					continue
				}
				for _, nestedField := range block.Fields {
					resolved, err := resolveField(nestedField, itemMap[nestedField.Key])
					if err != nil {
						return nil, err
					}
					itemMap[nestedField.Key] = resolved
				}
				items[index] = itemMap
			}

			return items, nil
		default:
			return value, nil
		}
	}
	return func(fields models.JSONMap) error {
		for _, field := range schema.Fields {
			value, ok := fields[field.Key]
			if !ok {
				continue
			}
			resolved, err := resolveField(field, value)
			if err != nil {
				return err
			}
			fields[field.Key] = resolved
		}
		return nil
	}, nil
}

func collectPublicFieldIDs(kind string, fields []models.ContentField, values ...map[string]interface{}) map[uuid.UUID]struct{} {
	ids := map[uuid.UUID]struct{}{}
	for _, document := range values {
		// The visitor never fails; stored documents may hold malformed IDs,
		// which are skipped rather than rejected on the read path.
		_ = walkDocumentFields(fields, document, "", func(_ string, field models.ContentField, value any) error {
			if field.Type != kind {
				return nil
			}
			var rawIDs []string
			if field.Multiple {
				rawIDs, _ = interfaceArrayToStrings(value)
			} else if rawID, ok := value.(string); ok {
				rawIDs = []string{rawID}
			}
			for _, rawID := range rawIDs {
				if id, err := uuid.Parse(strings.TrimSpace(rawID)); err == nil {
					ids[id] = struct{}{}
				}
			}
			return nil
		})
	}
	return ids
}

func (s *ContentService) loadPublicMediaAssets(siteID string, fields []models.ContentField, chain []string, values ...map[string]interface{}) (map[string]models.Asset, error) {
	ids := collectPublicFieldIDs("media", fields, values...)

	result := map[string]models.Asset{}
	if len(ids) == 0 {
		return result, nil
	}
	assetIDs := make([]uuid.UUID, 0, len(ids))
	for id := range ids {
		assetIDs = append(assetIDs, id)
	}
	var assets []models.Asset
	if err := ReadyAssetVariants(s.db).Where("site_id = ? AND id IN ? AND deletion_pending = FALSE", siteID, assetIDs).Find(&assets).Error; err != nil {
		return nil, err
	}
	if err := localizeAssets(s.db, assets, chain); err != nil {
		return nil, err
	}
	for _, asset := range assets {
		result[asset.ID.String()] = asset
	}
	return result, nil
}

// localizeAssets replaces each asset's alt text and caption with the first
// translated value along chain, keeping the base values otherwise.
func localizeAssets(db *gorm.DB, assets []models.Asset, chain []string) error {
	if len(assets) == 0 || len(chain) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, 0, len(assets))
	for _, asset := range assets {
		ids = append(ids, asset.ID)
	}
	var rows []models.AssetTranslation
	if err := db.Where("asset_id IN ? AND locale_code IN ?", ids, chain).Find(&rows).Error; err != nil {
		return err
	}
	translations := map[uuid.UUID]map[string]models.AssetTranslation{}
	for _, row := range rows {
		if translations[row.AssetID] == nil {
			translations[row.AssetID] = map[string]models.AssetTranslation{}
		}
		translations[row.AssetID][row.LocaleCode] = row
	}
	for index := range assets {
		byLocale := translations[assets[index].ID]
		assets[index].AltText = localizedText(chain, byLocale, func(t models.AssetTranslation) string { return t.AltText }, assets[index].AltText)
		assets[index].Caption = localizedText(chain, byLocale, func(t models.AssetTranslation) string { return t.Caption }, assets[index].Caption)
	}
	return nil
}

func resolveMediaFieldFromAssets(field models.ContentField, value any, assets map[string]models.Asset) (any, error) {
	if value == nil {
		return nil, nil
	}
	resolveOne := func(rawValue string) any {
		assetUUID, err := uuid.Parse(strings.TrimSpace(rawValue))
		if err != nil {
			return rawValue
		}
		asset, ok := assets[assetUUID.String()]
		if !ok {
			return rawValue
		}
		presented := PresentAsset(asset)
		return models.JSONMap{
			"id":                     asset.ID.String(),
			"filename":               asset.Filename,
			"url":                    asset.URL,
			"mime_type":              asset.MimeType,
			"size_bytes":             asset.SizeBytes,
			"width":                  asset.Width,
			"height":                 asset.Height,
			"is_animated":            asset.IsAnimated,
			"transformable":          presented.Transformable,
			"transform_block_reason": presented.TransformBlockReason,
			"thumbnail":              presented.Thumbnail,
			"variants":               presented.Variants,
			"alt_text":               asset.AltText,
			"caption":                asset.Caption,
		}
	}

	if field.Multiple {
		ids, err := interfaceArrayToStrings(value)
		if err != nil {
			return nil, err
		}

		resolved := make([]any, 0, len(ids))
		for _, id := range ids {
			resolved = append(resolved, resolveOne(id))
		}
		return resolved, nil
	}

	rawID, ok := value.(string)
	if !ok {
		return value, nil
	}
	return resolveOne(rawID), nil
}

func resolveReferenceFieldFromEntries(field models.ContentField, value any, references map[string]models.JSONMap) (any, error) {
	if value == nil {
		return nil, nil
	}
	resolveOne := func(rawValue string) (any, error) {
		id, err := uuid.Parse(strings.TrimSpace(rawValue))
		if err != nil {
			return rawValue, nil
		}
		if item, ok := references[id.String()]; ok {
			return item, nil
		}
		return rawValue, nil
	}

	if field.Multiple {
		ids, err := interfaceArrayToStrings(value)
		if err != nil {
			return nil, err
		}

		resolved := make([]any, 0, len(ids))
		for _, id := range ids {
			item, err := resolveOne(id)
			if err != nil {
				return nil, err
			}
			resolved = append(resolved, item)
		}
		return resolved, nil
	}

	rawID, ok := value.(string)
	if !ok {
		return value, nil
	}
	return resolveOne(rawID)
}
