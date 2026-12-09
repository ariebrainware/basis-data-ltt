package endpoint

import (
	"errors"
	"fmt"
	"os"

	"github.com/ariebrainware/basis-data-ltt/model"
	"github.com/ariebrainware/basis-data-ltt/util"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const signatureDir = "uploads/signatures"

// DownloadSignature serves a patient's signature image to staff. Signatures
// are personal data, so they are no longer served as public static files: the
// file must belong to a patient record, and therapists only get the
// signatures of patients they have treated.
func DownloadSignature(c *gin.Context) {
	name, err := sanitizeAttachmentFilename(c.Param("filename"))
	if err != nil {
		util.CallUserError(c, util.APIErrorParams{Msg: "Invalid filename", Err: err})
		return
	}
	db, ok := getDBOrAbort(c)
	if !ok {
		return
	}

	notFound := func() {
		util.CallErrorNotFound(c, util.APIErrorParams{Msg: "Signature not found", Err: fmt.Errorf("signature not found")})
	}

	// The stored path is passed as a bound parameter, never spliced into SQL.
	storedPath := fmt.Sprintf("%s/%s", signatureDir, name)
	var patient model.Patient
	err = db.Where("signature_path = ?", storedPath).First(&patient).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		notFound()
		return
	}
	if err != nil {
		util.CallServerError(c, util.APIErrorParams{Msg: "Failed to load signature", Err: err})
		return
	}
	if err := ensureCallerMayAccessPatient(c, db, patient); err != nil {
		return
	}

	path, err := resolveAttachmentPath(signatureDir, name)
	if err != nil {
		notFound()
		return
	}
	if fi, statErr := os.Stat(path); statErr != nil || fi.IsDir() {
		notFound()
		return
	}
	setAttachmentSecurityHeaders(c)
	c.Header("Cache-Control", "private, no-store")
	c.File(path)
}
