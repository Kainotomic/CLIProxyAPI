package logging

import "net/http"

// ImageRequestModelContextKey holds the validated image model, without its payload.
const ImageRequestModelContextKey = "IMAGE_REQUEST_LOG_MODEL"

// IsImageRequest identifies routes whose prompts and pictures must never enter logs.
func IsImageRequest(req *http.Request) bool {
	if req == nil || req.URL == nil {
		return false
	}
	return req.URL.Path == "/v1/images/generations" || req.URL.Path == "/v1/images/edits"
}
