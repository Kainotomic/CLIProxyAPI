package logging

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	log "github.com/sirupsen/logrus"
)

func TestImageApplicationLogsOmitPrivateErrorsAndRecoveryDump(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var appLog, recoveryLog bytes.Buffer
	oldOutput, oldErrorWriter := log.StandardLogger().Out, gin.DefaultErrorWriter
	log.SetOutput(&appLog)
	gin.DefaultErrorWriter = &recoveryLog
	t.Cleanup(func() {
		log.SetOutput(oldOutput)
		gin.DefaultErrorWriter = oldErrorWriter
	})
	for _, route := range []string{"/v1/images/edits", "/v1/images/generations", "/v1/responses"} {
		for _, panics := range []bool{false, true} {
			appLog.Reset()
			recoveryLog.Reset()
			router := gin.New()
			router.Use(GinLogrusLogger(), GinLogrusRecovery())
			router.POST(route, func(c *gin.Context) {
				if panics {
					panic("private-panic data:image/png;base64,secret")
				}
				_ = c.Error(errors.New("private-error data:image/png;base64,secret"))
				c.Status(http.StatusBadRequest)
			})
			req := httptest.NewRequest(http.MethodPost, route+"?prompt=private-query", nil)
			req.Header.Set("X-Prompt", "private-header")
			resp := httptest.NewRecorder()
			router.ServeHTTP(resp, req)
			content := appLog.String() + recoveryLog.String()
			imageRoute := route != "/v1/responses"
			if imageRoute {
				for _, secret := range []string{"private-panic", "private-error", "private-query", "private-header", "data:image"} {
					if strings.Contains(content, secret) {
						t.Errorf("%s panics=%t leaked %q: %s", route, panics, secret, content)
					}
				}
			} else if !strings.Contains(content, "private-query") || (!panics && !strings.Contains(content, "private-error")) || (panics && !strings.Contains(content, "private-panic")) {
				t.Errorf("other route logging changed: %s", content)
			}
			if !strings.Contains(content, route) {
				t.Errorf("log missing route %s", route)
			}
		}
	}
}
