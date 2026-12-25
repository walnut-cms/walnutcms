// Package request provides the shared HTTP request parsing contract.
package request

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/walnut-cms/walnutcms/internal/handlers/response"
)

// DecodeJSON accepts exactly one non-null JSON value. Route middleware owns
// body-size limits, including the larger limits for batch import routes.
// Unknown fields remain permitted unless a route explicitly opts into strict decoding.
func DecodeJSON[T any](w http.ResponseWriter, r *http.Request, dst *T) bool {
	return decodeJSON(w, r, dst, false, false)
}

// DecodeOptionalJSON also accepts an empty body, but never ignores malformed input.
func DecodeOptionalJSON[T any](w http.ResponseWriter, r *http.Request, dst *T) bool {
	return decodeJSON(w, r, dst, true, false)
}

func DecodeStrictJSON[T any](w http.ResponseWriter, r *http.Request, dst *T) bool {
	return decodeJSON(w, r, dst, false, true)
}

// DecodeStrictJSONField applies the strict body contract to a JSON value
// carried in a form field, such as the metadata part of a multipart upload.
func DecodeStrictJSONField[T any](w http.ResponseWriter, value string, dst *T) bool {
	if _, err := decodeValue(strings.NewReader(value), dst, false, true); err != nil {
		response.BadRequest(w, "Invalid request body")
		return false
	}
	return true
}

func decodeJSON[T any](w http.ResponseWriter, r *http.Request, dst *T, optional, strict bool) bool {
	if r.Body == nil {
		if optional {
			return true
		}
		response.BadRequest(w, "Invalid request body")
		return false
	}
	if _, err := decodeValue(r.Body, dst, optional, strict); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			response.Error(w, http.StatusRequestEntityTooLarge, "request_too_large", "Request body too large")
		} else {
			response.BadRequest(w, "Invalid request body")
		}
		return false
	}
	return true
}

// decodeValue decodes exactly one non-null JSON value into dst. It reports
// false without error when optional input is empty.
func decodeValue[T any](reader io.Reader, dst *T, optional, strict bool) (bool, error) {
	decoder := json.NewDecoder(reader)
	if strict {
		decoder.DisallowUnknownFields()
	}
	// Decode into a temporary pointer so null can be rejected and callers never
	// observe a partially decoded request, including on trailing-data errors.
	var value *T
	err := decoder.Decode(&value)
	if optional && err == io.EOF {
		return false, nil
	}
	if err == nil && value == nil {
		err = errors.New("null request body")
	}
	if err == nil {
		var trailing json.RawMessage
		if trailingErr := decoder.Decode(&trailing); trailingErr != io.EOF {
			err = trailingErr
			if err == nil {
				err = errors.New("multiple JSON values")
			}
		}
	}
	if err != nil {
		return false, err
	}
	*dst = *value
	return true, nil
}
