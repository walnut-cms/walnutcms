package response

import (
	"encoding/json"
	"log/slog"
	"net/http"

	chimiddleware "github.com/go-chi/chi/v5/middleware"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	"github.com/walnut-cms/walnutcms/internal/pagination"
)

type APIResponse struct {
	Data interface{} `json:"data"`
	Meta *Meta       `json:"meta,omitempty"`
}

type Meta struct {
	Total   int64 `json:"total,omitempty"`
	Limit   int   `json:"limit,omitempty"`
	Offset  int   `json:"offset,omitempty"`
	HasMore bool  `json:"hasMore,omitempty"`
}

type APIError struct {
	Error ErrorDetail `json:"error"`
}

type ErrorDetail struct {
	Code    string                 `json:"code"`
	Message string                 `json:"message"`
	Details map[string]interface{} `json:"details,omitempty"`
}

func JSON(w http.ResponseWriter, statusCode int, data interface{}) {
	JSONWithMeta(w, statusCode, data, nil)
}

func JSONWithMeta(w http.ResponseWriter, statusCode int, data interface{}, meta *Meta) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	json.NewEncoder(w).Encode(APIResponse{Data: data, Meta: meta})
}

func Paginated(w http.ResponseWriter, items interface{}, total int64, limit, offset int) {
	JSONWithMeta(w, http.StatusOK, items, &Meta{
		Total:   total,
		Limit:   limit,
		Offset:  offset,
		HasMore: pagination.HasMore(total, limit, offset),
	})
}

func Error(w http.ResponseWriter, statusCode int, code, message string) {
	ErrorWithDetails(w, statusCode, code, message, nil)
}

func ErrorWithDetails(w http.ResponseWriter, statusCode int, code, message string, details map[string]interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	json.NewEncoder(w).Encode(APIError{
		Error: ErrorDetail{
			Code:    code,
			Message: message,
			Details: details,
		},
	})
}

func NotFound(w http.ResponseWriter, resource string) {
	Error(w, http.StatusNotFound, "not_found", resource+" not found")
}

func BadRequest(w http.ResponseWriter, message string) {
	Error(w, http.StatusBadRequest, "bad_request", message)
}

func ValidationError(w http.ResponseWriter, message string, details map[string]interface{}) {
	ErrorWithDetails(w, http.StatusBadRequest, "validation_error", message, details)
}

func Unauthorized(w http.ResponseWriter, message string) {
	Error(w, http.StatusUnauthorized, "unauthorized", message)
}

func Forbidden(w http.ResponseWriter, message string) {
	Error(w, http.StatusForbidden, "forbidden", message)
}

func Conflict(w http.ResponseWriter, message string) {
	Error(w, http.StatusConflict, "conflict", message)
}

func InternalError(w http.ResponseWriter, message string) {
	Error(w, http.StatusInternalServerError, "internal_error", message)
}

func NoContent(w http.ResponseWriter) {
	w.WriteHeader(http.StatusNoContent)
}

// ServiceError writes an error returned by a service. Client-facing errors
// (see package apperror) keep their message and map to 400, 403, or 409.
// Every other error is logged with the request ID and answered with a generic
// 500 carrying internalMessage, so database and driver details never reach
// the client. Callers handle resource-specific cases such as not-found first.
func ServiceError(w http.ResponseWriter, r *http.Request, err error, internalMessage string) {
	if appErr, ok := apperror.As(err); ok {
		code := appErr.Code()
		switch appErr.Kind() {
		case apperror.KindForbidden:
			Error(w, http.StatusForbidden, codeOr(code, "forbidden"), appErr.Error())
		case apperror.KindConflict:
			Error(w, http.StatusConflict, codeOr(code, "conflict"), appErr.Error())
		default:
			ErrorWithDetails(w, http.StatusBadRequest, codeOr(code, "validation_error"), appErr.Error(), nil)
		}
		return
	}
	slog.ErrorContext(r.Context(), internalMessage,
		"error", err,
		"method", r.Method,
		"path", r.URL.Path,
		"request_id", chimiddleware.GetReqID(r.Context()),
	)
	InternalError(w, internalMessage)
}

func codeOr(code string, fallback string) string {
	if code != "" {
		return code
	}
	return fallback
}
