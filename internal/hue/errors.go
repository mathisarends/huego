package hue

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

var (
	ErrInvalidResponse = errors.New("bridge returned invalid JSON")
	ErrUnknownState    = errors.New("bridge did not report the power state")
)

type TransportError struct {
	Host string
	Err  error
}

func (e *TransportError) Error() string {
	return fmt.Sprintf("cannot reach the Hue bridge at %s: %v", e.Host, e.Err)
}

func (e *TransportError) Unwrap() error { return e.Err }

type ResponseErrorList struct {
	Operation string
	Errors    []ResponseError
}

func (e *ResponseErrorList) Error() string {
	descriptions := make([]string, len(e.Errors))
	for i, failure := range e.Errors {
		descriptions[i] = failure.Description
	}
	return fmt.Sprintf("bridge could not %s: %s", e.Operation, strings.Join(descriptions, "; "))
}

type UnsupportedSettingError struct {
	TargetID string
	Message  string
}

func (e *UnsupportedSettingError) Error() string { return e.Message }

type ResourceNotFoundError struct {
	Message string
}

func (e *ResourceNotFoundError) Error() string { return e.Message }

func newResourceNotFoundError(format string, args ...any) error {
	return &ResourceNotFoundError{Message: fmt.Sprintf(format, args...)}
}

// APIError is returned for any non-2xx response from the bridge's CLIP v2 API.
type APIError struct {
	StatusCode int
	Message    string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("hue bridge error (%d): %s", e.StatusCode, e.description())
}

// description prefers the bridge's own error descriptions over the raw
// response body.
func (e *APIError) description() string {
	var body struct {
		Errors []ResponseError `json:"errors"`
	}
	if json.Unmarshal([]byte(e.Message), &body) != nil || len(body.Errors) == 0 {
		return strings.TrimSpace(e.Message)
	}
	descriptions := make([]string, len(body.Errors))
	for i, responseError := range body.Errors {
		descriptions[i] = responseError.Description
	}
	return strings.Join(descriptions, "; ")
}

// AmbiguousNameError is returned when a name matches more than one resource.
// Candidates holds identifiers the caller can pass instead to disambiguate.
type AmbiguousNameError struct {
	ResourceType string
	Name         string
	Candidates   []string
	Matches      []Candidate
}

type Candidate struct {
	ID      string             `json:"id"`
	Name    string             `json:"name"`
	Display string             `json:"display,omitempty"`
	Group   *ResourceReference `json:"group,omitempty"`
}

func (e *AmbiguousNameError) Error() string {
	return fmt.Sprintf("%d %ss are named %q; use one of: %s", len(e.Candidates), e.ResourceType, e.Name, strings.Join(e.Candidates, ", "))
}
