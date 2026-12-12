package endpoint

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ariebrainware/basis-data-ltt/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDownloadSignature(t *testing.T) {
	f := setupScopeFixture(t)
	t.Chdir(t.TempDir())
	require.NoError(t, os.MkdirAll(signatureDir, 0o755))
	png := append([]byte{}, pngMagic...)
	for _, name := range []string{"sig_b.png", "orphan.png"} {
		require.NoError(t, os.WriteFile(filepath.Join(signatureDir, name), png, 0o644))
	}
	require.NoError(t, f.db.Model(&model.Patient{}).Where("id = ?", f.patientB.ID).
		Update("signature_path", signatureDir+"/sig_b.png").Error)

	asAdmin := func(c *gin.Context) {
		c.Set("role_id", model.RoleAdmin)
		c.Set("user_id", uint(999))
		DownloadSignature(c)
	}
	f.r.GET("/admin/uploads/signatures/:filename", asAdmin)
	f.r.GET("/ther/uploads/signatures/:filename", asTherapist(f.userA, DownloadSignature))

	cases := []struct {
		path string
		want int
	}{
		{"/admin/uploads/signatures/sig_b.png", http.StatusOK},
		{"/admin/uploads/signatures/orphan.png", http.StatusNotFound}, // not linked to a patient
		{"/admin/uploads/signatures/..%2Fx.png", http.StatusNotFound}, // router never matches a traversal
		{"/ther/uploads/signatures/sig_b.png", http.StatusOK},         // therapists may read any patient (#338)
	}
	for _, tc := range cases {
		// The helper's JSON decode error is ignored: the PNG and gin's plain
		// 404 page are not JSON. Only the status and headers matter here.
		w, _, _ := performRequest(f.r, requestSpec{method: http.MethodGet, requestPath: tc.path})
		assert.Equal(t, tc.want, w.Code, tc.path)
		if tc.want == http.StatusOK {
			assert.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))
			assert.Equal(t, fmt.Sprint(len(png)), w.Header().Get("Content-Length"))
		}
	}
}

func TestSaveSignatureFile_RejectsOversizedInputBeforeDecoding(t *testing.T) {
	huge := "data:image/png;base64," + strings.Repeat("A", maxSignatureEncodedLen)
	if _, err := saveSignatureFile(huge); err == nil {
		t.Fatal("expected oversized signature to be rejected")
	}
}
