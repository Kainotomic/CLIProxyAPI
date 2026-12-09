package middleware

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/interfaces"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/logging"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor/helps"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/api/handlers/openai"
)

func readImageErrorLog(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), "error-") || !strings.HasSuffix(entries[0].Name(), ".log") {
		t.Fatalf("expected only one error log, got %v", entries)
	}
	content, err := os.ReadFile(filepath.Join(dir, entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// Exercise the actual edits handler's 400 path, including a multipart reference image.
func TestImageEditsHTTP400ErrorLogOmitsPayload(t *testing.T) {
	for _, fullLog := range []bool{false, true} {
		for _, multipartBody := range []bool{false, true} {
			t.Run(fmt.Sprintf("full=%t/multipart=%t", fullLog, multipartBody), func(t *testing.T) {
				var payload bytes.Buffer
				contentType := "application/json"
				if multipartBody {
					writer := multipart.NewWriter(&payload)
					if err := writer.WriteField("model", "gpt-image-2"); err != nil {
						t.Fatal(err)
					}
					// An empty prompt fails validation before any upstream call.
					file, err := writer.CreateFormFile("image", "private-reference.png")
					if err != nil {
						t.Fatal(err)
					}
					if _, err = io.WriteString(file, "private-image-bytes"); err != nil {
						t.Fatal(err)
					}
					if err = writer.Close(); err != nil {
						t.Fatal(err)
					}
					contentType = writer.FormDataContentType()
				} else {
					// The test has no configured provider, so this valid model fails locally.
					payload.WriteString(`{"model":"gpt-image-2","prompt":"private-customer-prompt"}`)
				}
				size := payload.Len()
				dir := t.TempDir()
				router := gin.New()
				router.Use(RequestLoggingMiddleware(logging.NewFileRequestLogger(fullLog, dir, "", 10)))
				handler := &openai.OpenAIAPIHandler{}
				router.POST("/v1/images/edits", func(c *gin.Context) {
					CaptureAuthenticatedRequestBody(c)
					handler.ImagesEdits(c)
				})
				req := httptest.NewRequest(http.MethodPost, "/v1/images/edits", &payload)
				req.Header.Set("Content-Type", contentType)
				resp := httptest.NewRecorder()
				router.ServeHTTP(resp, req)
				if resp.Code != http.StatusBadRequest || !strings.Contains(resp.Body.String(), `"error"`) {
					t.Fatalf("response = %d %s", resp.Code, resp.Body)
				}
				content := readImageErrorLog(t, dir)
				for _, want := range []string{"/v1/images/edits", "Model: gpt-image-2", "Status: 400", "Error: Bad Request", fmt.Sprintf("Request Size: %d bytes", size), "Timestamp:", "Duration:"} {
					if !strings.Contains(content, want) {
						t.Errorf("log missing %q: %s", want, content)
					}
				}
				for _, secret := range []string{"private-customer-prompt", "private-reference.png", "private-image-bytes"} {
					if strings.Contains(content, secret) {
						t.Errorf("log leaked %q", secret)
					}
				}
			})
		}
	}
}

func TestImageErrorLogsExcludeAlternatePayloadPaths(t *testing.T) {
	for _, fullLog := range []bool{false, true} {
		for _, route := range []string{"/v1/images/edits", "/v1/images/generations"} {
			for _, failure := range []string{"safety400", "queue429", "upstream502", "stream400"} {
				t.Run(fmt.Sprintf("full=%t%s/%s", fullLog, route, failure), func(t *testing.T) {
					dir := t.TempDir()
					logger := logging.NewFileRequestLogger(fullLog, dir, "", 10)
					cfg := &config.Config{SDKConfig: config.SDKConfig{RequestLog: fullLog}}
					router := gin.New()
					router.Use(RequestLoggingMiddleware(logger))
					router.POST(route, func(c *gin.Context) {
						CaptureAuthenticatedRequestBody(c)
						body, err := io.ReadAll(c.Request.Body)
						if err != nil {
							t.Fatal(err)
						}
						ctx := context.WithValue(c.Request.Context(), "gin", c)
						c.Set(logging.ImageRequestModelContextKey, "gpt-image-2")
						helps.RecordAPIRequest(ctx, cfg, helps.UpstreamRequestLog{URL: "https://upstream/v1/images/edits", Body: body})
						helps.RecordAPIResponseError(ctx, cfg, errors.New(string(body)))
						helps.RecordAPIResponseMetadata(ctx, cfg, 400, http.Header{"X-Echo": {string(body)}})
						helps.AppendAPIResponseChunk(ctx, cfg, body)
						if _, exists := c.Get(logging.APIRequestSourceContextKey); exists {
							t.Error("image logging created an upstream request spool")
						}
						if _, exists := c.Get(logging.DeferredAPIResponseContextKey); exists {
							t.Error("image logging created a deferred upstream capture")
						}
						if wrapper := c.Writer.(*ResponseWriterWrapper); wrapper.currentCapturedRequestBody() != nil {
							t.Error("image logging captured the incoming body")
						}
						// Even overrides and legacy/plugin context sections must not bypass redaction.
						for _, key := range []string{requestBodyOverrideContextKey, responseBodyOverrideContextKey, "API_REQUEST", "API_RESPONSE", "API_WEBSOCKET_TIMELINE", websocketTimelineOverrideContextKey} {
							c.Set(key, body)
						}
						for _, key := range []string{logging.APIRequestSourceContextKey, logging.APIResponseSourceContextKey, logging.WebsocketTimelineSourceContextKey, logging.APIWebsocketTimelineSourceContextKey} {
							source, errSource := logging.NewFileBodySourceInDir(dir, "legacy")
							if errSource != nil {
								t.Fatal(errSource)
							}
							if errAppend := source.AppendBytes(body); errAppend != nil {
								t.Fatal(errAppend)
							}
							c.Set(key, source)
						}
						status := http.StatusBadRequest
						if failure == "queue429" {
							status = http.StatusTooManyRequests
						} else if failure == "upstream502" {
							status = http.StatusBadGateway
						}
						c.Set("API_RESPONSE_ERROR", []*interfaces.ErrorMessage{{StatusCode: status, Error: errors.New(string(body)), DirectResponse: true, Body: body, Headers: http.Header{"X-Echo": {string(body)}}}})
						c.Header("X-Echo", string(body))
						if failure == "stream400" {
							c.Header("Content-Type", "text/event-stream")
							c.Status(http.StatusOK)
							_, _ = c.Writer.WriteString("data: " + string(body) + "\n\n")
							c.Writer.Flush()
						} else {
							c.Data(status, "application/json", body)
						}
					})
					secret := `{"prompt":"private-prompt","image":"data:image/png;base64,c2VjcmV0LWltYWdl"}`
					req := httptest.NewRequest(http.MethodPost, route+"?prompt=private-query", strings.NewReader(secret))
					req.ContentLength = -1 // Count unknown-length bodies without retaining them.
					req.Header.Set("X-Prompt", "private-header")
					resp := httptest.NewRecorder()
					router.ServeHTTP(resp, req)
					if !strings.Contains(resp.Body.String(), "private-prompt") {
						t.Fatal("logging changed the client response")
					}
					content := readImageErrorLog(t, dir)
					for _, marker := range []string{"private-prompt", "c2VjcmV0LWltYWdl", "private-query", "private-header", "data:image"} {
						if strings.Contains(content, marker) {
							t.Errorf("log leaked %q: %s", marker, content)
						}
					}
					for _, want := range []string{route, "Model: gpt-image-2", fmt.Sprintf("Request Size: %d bytes", len(secret)), "Duration:", "Error:"} {
						if !strings.Contains(content, want) {
							t.Errorf("log missing %q: %s", want, content)
						}
					}
				})
			}
		}
	}
}
