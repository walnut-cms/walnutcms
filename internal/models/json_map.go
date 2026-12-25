package models

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
)

type JSONMap map[string]interface{}

func (j JSONMap) Value() (driver.Value, error) {
	if j == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(j)
}

func (j *JSONMap) Scan(value interface{}) error {
	if j == nil {
		return fmt.Errorf("json map scan target is nil")
	}

	if value == nil {
		*j = make(JSONMap)
		return nil
	}

	switch typedValue := value.(type) {
	case []byte:
		if len(typedValue) == 0 {
			*j = make(JSONMap)
			return nil
		}
		return json.Unmarshal(typedValue, j)
	case string:
		if typedValue == "" {
			*j = make(JSONMap)
			return nil
		}
		return json.Unmarshal([]byte(typedValue), j)
	default:
		return fmt.Errorf("unsupported JSONMap scan type %T", value)
	}
}
