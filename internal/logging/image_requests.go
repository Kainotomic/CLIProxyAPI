package logging

import "net/http"

// ImageRequestModelContextKey holds the validated image model, without its payload.
const ImageRequestModelContextKey = "IMAGE_REQUEST_LOG_MODEL"

// IsImageRequest identifies routes whose prompts and pictures must never enter logs.
func IsImageRequest(req *http.Request) bool {
	if req == nil || req.URL == nil {
		return false
	}
	return IsImageRequestPath(req.URL.Path)
}

// IsImageRequestPath identifies the request paths that require image log redaction.
func IsImageRequestPath(path string) bool {
	return path == "/v1/images/generations" || path == "/v1/images/edits"
}
