package services

import (
	"bytes"
	"encoding/json"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
)

// preserveUnrecognizedDocumentFields is used only after a rollback, while a
// newer release's data is retained. Keys the running release's schema cannot
// describe are carried into the new version even when an older editor sends
// only the fields it understands. Known fields keep the normal replacement
// semantics, so a field removed from a content type is not retained.
func preserveUnrecognizedDocumentFields(previous, document models.JSONMap, schema models.ContentSchema) (models.JSONMap, error) {
	result := make(models.JSONMap, len(previous)+len(document))
	known := make(map[string]bool, len(schema.Fields))
	for _, field := range schema.Fields {
		known[field.Key] = true
	}
	for key, value := range previous {
		if !known[key] {
			result[key] = value
		}
	}
	for key, value := range document {
		if !known[key] {
			old, exists := previous[key]
			oldJSON, _ := json.Marshal(old)
			newJSON, _ := json.Marshal(value)
			if !exists || !bytes.Equal(oldJSON, newJSON) {
				return nil, apperror.Conflictf("field %s belongs to an unrecognized format and cannot be rewritten by this release", key)
			}
		}
		result[key] = value
	}
	return result, nil
}

func recognizedDocumentFields(document models.JSONMap, schema models.ContentSchema) models.JSONMap {
	result := models.JSONMap{}
	for _, field := range schema.Fields {
		if value, exists := document[field.Key]; exists {
			result[field.Key] = value
		}
	}
	return result
}

// requireRecognizedContentType lets an older release edit a content type after
// a rollback unless the stored definition has settings it does not know, which
// saving would drop. Only that content type waits for the upgrade.
func requireRecognizedContentType(db *gorm.DB, contentType models.ContentType) error {
	ahead, err := database.DatabaseAheadOfRuntime(db)
	if err != nil || !ahead {
		return err
	}
	if !contentSchemaRecognized(contentType.Schema) {
		return apperror.Conflictf("%w: content type %s uses field settings this release does not know; upgrade to edit it",
			database.ErrRetainedNewerData, contentType.Key)
	}
	// Saving replaces the content type's taxonomy binding rows.
	return database.RequireRewritableTables(db, &models.ContentTypeTaxonomy{})
}

// contentSchemaRecognized reports whether every property and field type of a
// stored schema is understood by this release.
func contentSchemaRecognized(raw models.JSONMap) bool {
	payload, err := json.Marshal(raw)
	if err != nil {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	var schema models.ContentSchema
	if err := decoder.Decode(&schema); err != nil {
		return false
	}
	return validateSchema(schema) == nil
}
