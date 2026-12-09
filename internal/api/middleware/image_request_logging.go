package middleware

import (
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/logging"
)

func (w *ResponseWriterWrapper) logImageRequest(c *gin.Context, status int, failed, force bool) error {
	if failed && status < http.StatusBadRequest {
		status = http.StatusBadGateway
		if w.panicked {
			status = http.StatusInternalServerError
		}
	}
	model := c.GetString(logging.ImageRequestModelContextKey)
	if model == "" {
		model = "<unknown>"
	}
	size := c.Request.ContentLength
	if capture := w.requestInfo.deferredBodyCapture; capture != nil && size < 0 {
		size = capture.bytesRead
	}
	metadata := fmt.Sprintf("Model: %s\nRequest Size: %d bytes\nDuration: %s\n", model, size, time.Since(w.requestInfo.Timestamp))
	if failed {
		// Upstream errors can echo any part of the request. Only locally generated
		// status text is safe; do not serialize errors, overrides or response bodies.
		metadata += "Error: " + http.StatusText(status) + "\n"
	}
	return w.logRequest(nil, status, nil, []byte(metadata), nil, nil, nil, nil, nil, nil, nil, nil, time.Time{}, nil, force)
}
