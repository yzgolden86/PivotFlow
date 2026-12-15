package app

import (
	"net/http"
	"net/http/httptest"

	"github.com/gin-gonic/gin"
)

func newTrustedProxyTestRouter(authService *AuthService, trusted []string) *gin.Engine {
	router := gin.New()
	_ = router.SetTrustedProxies(trusted)
	if authService != nil {
		router.POST("/login", authService.HandleLogin)
	}
	router.GET("/client-ip", func(c *gin.Context) {
		c.String(http.StatusOK, c.ClientIP())
	})
	return router
}

func performTrustedProxyRequest(router http.Handler, request *http.Request) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}
