package endpoint

import (
	"bytes"
	"io"
	"mime/multipart"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
)

var unsafeUploadNameChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// safeUploadName reduces a client-supplied filename to a base name made of
// characters the attachment download routes accept.
func safeUploadName(name string) string {
	base := filepath.Base(strings.ReplaceAll(name, `\`, "/"))
	base = unsafeUploadNameChars.ReplaceAllString(base, "_")
	base = strings.Trim(base, "._")
	if base == "" {
		return "attachment"
	}
	if len(base) > 120 {
		ext := filepath.Ext(base)
		if len(ext) > 10 {
			ext = ""
		}
		base = base[:120-len(ext)] + ext
	}
	return base
}

// readUploadHead reads the first bytes of an uploaded file for content
// sniffing and rewinds it so it can still be saved in full.
func readUploadHead(file multipart.File) ([]byte, error) {
	buf := make([]byte, 512)
	n, err := io.ReadFull(file, buf)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return nil, err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return buf[:n], nil
}

var (
	oleCompoundMagic = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1} // legacy .doc
	zipMagic         = []byte{'P', 'K', 0x03, 0x04}                           // .docx
)

// isAllowedPatientAttachmentType accepts the formats the registration and
// treatment forms offer: pdf, doc, docx, jpeg, png and heic/heif photos.
func isAllowedPatientAttachmentType(filename string, head []byte) bool {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".doc":
		return bytes.HasPrefix(head, oleCompoundMagic)
	case ".docx":
		return bytes.HasPrefix(head, zipMagic)
	case ".heif":
		return isValidHEICContent(head)
	default:
		return isAllowedTransactionAttachmentType(filename, head)
	}
}

// inlineSafeAttachmentExts are formats a browser renders without running
// scripts. Anything else (including legacy uploads made before types were
// checked) is sent as a download.
var inlineSafeAttachmentExts = map[string]bool{
	".pdf":  true,
	".jpg":  true,
	".jpeg": true,
	".png":  true,
}

// setAttachmentSecurityHeaders stops browsers from sniffing a stored file into
// HTML and from running scripts in it if it is opened directly.
func setAttachmentSecurityHeaders(c *gin.Context) {
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Security-Policy", "default-src 'none'; img-src 'self' data:; style-src 'unsafe-inline'; frame-ancestors 'none'")
}

// serveAttachmentFile serves a stored attachment with the security headers,
// forcing a download for formats that are not safe to render inline.
func serveAttachmentFile(c *gin.Context, path string) {
	setAttachmentSecurityHeaders(c)
	name := filepath.Base(path)
	if !inlineSafeAttachmentExts[strings.ToLower(filepath.Ext(name))] {
		c.FileAttachment(path, name)
		return
	}
	c.File(path)
}
