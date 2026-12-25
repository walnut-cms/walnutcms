package systemupdate

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/walnut-cms/walnutcms/internal/releaseversion"
)

func DecodeApplyRequest(reader io.Reader) (ApplyRequest, error) {
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	var request ApplyRequest
	if err := decoder.Decode(&request); err != nil {
		return ApplyRequest{}, fmt.Errorf("decode update request: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return ApplyRequest{}, errors.New("update request must contain one JSON object")
	}
	request.ExpectedVersion = strings.TrimSpace(request.ExpectedVersion)
	if _, err := releaseversion.Parse(request.ExpectedVersion); err != nil {
		return ApplyRequest{}, fmt.Errorf("invalid confirmed update version: %w", err)
	}
	return request, nil
}
