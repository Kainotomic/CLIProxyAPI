package executor

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/logging"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
	log "github.com/sirupsen/logrus"
)

func TestImageExecutorFailuresDoNotLogPayloads(t *testing.T) {
	var appLog bytes.Buffer
	logger := log.StandardLogger()
	oldOutput, oldLevel := logger.Out, logger.GetLevel()
	logger.SetOutput(&appLog)
	logger.SetLevel(log.DebugLevel)
	t.Cleanup(func() {
		logger.SetOutput(oldOutput)
		logger.SetLevel(oldLevel)
	})
	const secret = `{"error":{"message":"private-customer-prompt data:image/png;base64,c2VjcmV0LWltYWdl"}}`
	for _, route := range []string{"/v1/images/edits", "/v1/images/generations"} {
		for _, stream := range []bool{false, true} {
			for _, fullLog := range []bool{false, true} {
				for _, failure := range []string{"http400", "http429", "transport", "read"} {
					t.Run(fmt.Sprintf("%s/stream=%t/full=%t/%s", route, stream, fullLog, failure), func(t *testing.T) {
						appLog.Reset()
						server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
							_, _ = io.Copy(io.Discard, r.Body)
							w.Header().Set("Content-Type", "application/json")
							if failure == "read" {
								w.Header().Set("Content-Length", fmt.Sprint(len(secret)+100))
							} else if failure == "http429" {
								w.WriteHeader(http.StatusTooManyRequests)
							} else {
								w.WriteHeader(http.StatusBadRequest)
							}
							_, _ = io.WriteString(w, secret)
						}))
						defer server.Close()
						if failure == "transport" {
							server.Close()
						}
						ginCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
						ginCtx.Request = httptest.NewRequest(http.MethodPost, route, nil)
						ctx := context.WithValue(context.Background(), "gin", ginCtx)
						executor := NewOpenAICompatExecutor("openai-compatibility", &config.Config{SDKConfig: config.SDKConfig{RequestLog: fullLog}})
						auth := &cliproxyauth.Auth{Provider: "openai-compatibility", Attributes: map[string]string{"base_url": server.URL, "api_key": "test"}}
						req := cliproxyexecutor.Request{Model: "gpt-image-2", Payload: []byte(`{"model":"gpt-image-2","prompt":"private-customer-prompt","image":"data:image/png;base64,c2VjcmV0LWltYWdl"}`)}
						var err error
						if stream {
							result, errStream := executor.executeImagesStream(ctx, auth, req, cliproxyexecutor.Options{}, route)
							err = errStream
							if result != nil {
								for chunk := range result.Chunks {
									if chunk.Err != nil {
										err = chunk.Err
									}
								}
							}
						} else {
							_, err = executor.executeImages(ctx, auth, req, cliproxyexecutor.Options{}, route)
						}
						if err == nil {
							t.Fatal("expected upstream failure")
						}
						if strings.HasPrefix(failure, "http") && !strings.Contains(err.Error(), "private-customer-prompt") {
							t.Fatal("logging changed the returned upstream error")
						}
						for _, marker := range []string{"private-customer-prompt", "c2VjcmV0LWltYWdl"} {
							if strings.Contains(appLog.String(), marker) {
								t.Fatalf("application log leaked %q: %s", marker, appLog.String())
							}
						}
						if strings.HasPrefix(failure, "http") && !strings.Contains(appLog.String(), "upstream details omitted") {
							t.Fatal("expected safe debug error summary")
						}
						for _, key := range []string{logging.DeferredAPIRequestContextKey, "API_REQUEST", "API_RESPONSE"} {
							if _, exists := ginCtx.Get(key); exists {
								t.Fatalf("image executor retained %s", key)
							}
						}
					})
				}
			}
		}
	}
}
