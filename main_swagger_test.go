package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ariebrainware/basis-data-ltt/config"
	"github.com/gin-gonic/gin"
)

func TestIsSwaggerEnabled(t *testing.T) {
	cases := []struct {
		name, appEnv, flag string
		want               bool
	}{
		{"production default off", "production", "", false},
		{"unset env default off", "", "", false},
		{"staging default off", "staging", "", false},
		{"local default on", "local", "", true},
		{"test default on", "test", "", true},
		{"production explicit opt-in", "production", "true", true},
		{"local explicit opt-out", "local", "false", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ENABLE_SWAGGER", tc.flag)
			if got := isSwaggerEnabled(tc.appEnv); got != tc.want {
				t.Fatalf("isSwaggerEnabled(%q) with ENABLE_SWAGGER=%q = %v, want %v", tc.appEnv, tc.flag, got, tc.want)
			}
		})
	}
}

func TestSwaggerRouteNotServedInProduction(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("ENABLE_SWAGGER", "")
	for _, tc := range []struct {
		appEnv string
		want   int
	}{{"production", http.StatusNotFound}, {"local", http.StatusOK}} {
		r := gin.New()
		registerPublicRoutes(r, &config.Config{AppName: "test", AppEnv: tc.appEnv})
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/swagger/index.html", nil))
		if w.Code != tc.want {
			t.Fatalf("APPENV=%s: GET /swagger/index.html = %d, want %d", tc.appEnv, w.Code, tc.want)
		}
	}
}
